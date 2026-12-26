package payments

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/lenient"
	"github.com/ROKUMATE/tomato-live/internal/platform/money"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const (
	maxWebhookBytes = 64 << 10
	maxEventIDBytes = 255
	paymentSuccess  = "payment.succeeded"
)

// Config is how payments behave.
type Config struct {
	Secret string
	// AutoAccept moves a paid order to ACCEPTED without waiting for the restaurant.
	AutoAccept bool
	// WebhookURL is where the mock provider sends its events: our own webhook.
	WebhookURL string
	// Changed tells the followers of an order that it changed. It is called after
	// the commit. Required.
	Changed func(ctx context.Context, order uuid.UUID)
}

// Service handles the webhook and the mock provider.
type Service struct {
	pool   *pgxpool.Pool
	cfg    Config
	now    clock.Clock
	client *http.Client
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, cfg Config, now clock.Clock) *Service {
	return &Service{pool: pool, cfg: cfg, now: now, client: &http.Client{Timeout: mockTimeout}}
}

type event struct {
	ID   json.RawMessage `json:"id"`
	Data eventData       `json:"data"`
}

type eventData struct {
	OrderID string          `json:"order_id"`
	Amount  json.RawMessage `json:"amount"`
}

type webhookResponse struct {
	Received  bool `json:"received"`
	Duplicate bool `json:"duplicate"`
}

// Webhook handles POST /api/payments/webhook.
func (s *Service) Webhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// The signature covers the raw bytes, so nothing may parse them before this.
	body, err := respond.ReadBody(w, r, maxWebhookBytes)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	if err := verify([]byte(s.cfg.Secret), r.Header.Get(signatureHeader), body, s.now()); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	duplicate, err := s.receive(ctx, body)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, webhookResponse{Received: true, Duplicate: duplicate})
}

// receive applies a verified event, and reports whether it was a repeat.
func (s *Service) receive(ctx context.Context, body []byte) (duplicate bool, err error) {
	// Read the type alone first: events of other types may have any shape.
	var kind struct {
		Type string `json:"type"`
	}
	if err := respond.Unmarshal(body, &kind); err != nil {
		return false, err
	}
	if kind.Type == "" {
		return false, respond.Fields{"type": "is required, like " + paymentSuccess}.Err()
	}
	if kind.Type != paymentSuccess {
		return false, nil // not ours to act on, and an error would only make them retry
	}
	var e event
	if err := respond.Unmarshal(body, &e); err != nil {
		return false, err
	}
	problems := respond.Fields{}
	id, _ := lenient.ID(e.ID)
	if id == "" || len(id) > maxEventIDBytes || strings.ContainsFunc(id, unicode.IsControl) {
		problems["id"] = "must be 1 to 255 characters"
	}
	amount, err := money.Parse(lenient.Text(e.Data.Amount))
	if err != nil {
		problems["data.amount"] = "must be a number with at most 2 decimals"
	}
	if err := problems.Err(); err != nil {
		return false, err
	}
	orderID, err := uuid.Parse(e.Data.OrderID)
	if err != nil {
		return false, orders.ErrNotFound
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		duplicate, err = s.apply(ctx, tx, id, orderID, amount)
		return err
	})
	if err == nil && !duplicate {
		s.cfg.Changed(ctx, orderID)
	}
	return duplicate, err
}

// apply records the event and marks the order paid. The order is locked before
// the event is inserted. The other way round deadlocks: see ARCHITECTURE
// section 9.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, eventID string, orderID uuid.UUID, amount money.Money) (duplicate bool, err error) {
	order, err := orders.Lock(ctx, tx, orderID)
	if err != nil {
		return false, err
	}
	q := dbgen.New(tx)
	inserted, err := q.RecordPaymentEvent(ctx, dbgen.RecordPaymentEventParams{ID: eventID, OrderID: orderID, Amount: amount})
	if err != nil {
		return false, fmt.Errorf("record payment event: %w", err)
	}
	if inserted == 0 {
		return true, nil
	}
	if amount != order.Total {
		// The error rolls the event back, so a corrected one may reuse its id.
		return false, &respond.APIError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "AMOUNT_MISMATCH",
			Message: "The amount is not the order's total",
			Details: map[string]any{"amount": amount, "total": order.Total},
		}
	}
	if order.PaymentStatus != orders.PaymentPending {
		return false, nil // paid before, by another event: keep the record, change nothing
	}

	status := orders.PaymentPaid
	if order.Status == string(orders.Cancelled) {
		status = orders.RefundDue
	}
	if err := q.SetPaymentStatus(ctx, dbgen.SetPaymentStatusParams{ID: orderID, PaymentStatus: status}); err != nil {
		return false, fmt.Errorf("set payment status: %w", err)
	}
	provider := orders.Actor{Role: orders.PaymentWebhook}
	data, err := json.Marshal(map[string]any{"event_id": eventID, "amount": amount, "payment_status": status})
	if err != nil {
		return false, fmt.Errorf("encode event: %w", err)
	}
	if err := orders.AddEvent(ctx, tx, orderID, orders.EventPayment, "", "", provider, data); err != nil {
		return false, err
	}
	if s.cfg.AutoAccept && order.Status == string(orders.Placed) {
		_, err = orders.Transition(ctx, tx, orderID, orders.Accepted, provider)
	}
	return false, err
}
