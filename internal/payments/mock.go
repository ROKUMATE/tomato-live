package payments

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const mockTimeout = 10 * time.Second

type payRequest struct {
	OrderID string `json:"order_id"`
}

type payResponse struct {
	EventID string `json:"event_id"`
	webhookResponse
}

// MockPay handles POST /api/payments/mock/pay. It plays the payment provider: it
// signs an event and sends it to our own webhook over HTTP, so a demo goes
// through the same path as a real payment. Paying twice sends the same event.
func (s *Service) MockPay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in payRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	id, err := uuid.Parse(in.OrderID)
	if err != nil {
		respond.Error(ctx, w, respond.Fields{"order_id": "must be a UUID"}.Err())
		return
	}
	order, err := dbgen.New(s.pool).GetOrder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = orders.ErrNotFound
	}
	if err == nil {
		err = auth.RequireOwner(ctx, order.CustomerID)
	}
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}

	out := payResponse{EventID: "evt_mock_" + order.ID.String()}
	out.webhookResponse, err = s.send(r, out.EventID, order)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}

func (s *Service) send(r *http.Request, eventID string, order dbgen.Order) (webhookResponse, error) {
	var out webhookResponse
	body, err := json.Marshal(map[string]any{
		"id":   eventID,
		"type": paymentSuccess,
		"data": map[string]any{"order_id": order.ID, "amount": order.Total},
	})
	if err != nil {
		return out, fmt.Errorf("encode payment event: %w", err)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return out, fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(signatureHeader, sign([]byte(s.cfg.Secret), s.now(), body))
	res, err := s.client.Do(req)
	if err != nil {
		return out, fmt.Errorf("send webhook: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(res.Body, maxWebhookBytes))
	if err != nil {
		return out, fmt.Errorf("read webhook reply: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return out, fmt.Errorf("webhook answered %d: %s", res.StatusCode, reply)
	}
	if err := json.Unmarshal(reply, &out); err != nil {
		return out, fmt.Errorf("decode webhook reply: %w", err)
	}
	return out, nil
}
