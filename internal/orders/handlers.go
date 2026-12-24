package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/page"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/money"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// Config is how orders behave, and whom they tell. Every function is required.
type Config struct {
	EvalMode bool   // trust the prices that clients send
	Nudge    func() // an order is due for dispatch
	// Changed tells the followers of an order that it changed. It is called after
	// the commit.
	Changed func(ctx context.Context, order uuid.UUID)
	// Live adds the rider and the ETA to GET /api/orders/{id}.
	Live func(ctx context.Context, order dbgen.Order) (Live, error)
}

// Service serves the order and restaurant endpoints.
type Service struct {
	pool *pgxpool.Pool
	cfg  Config
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, cfg Config) *Service {
	return &Service{pool: pool, cfg: cfg}
}

// Routes adds the endpoints to r, which must already require a token.
func (s *Service) Routes(r chi.Router) {
	r.With(auth.RequireRole(auth.Customer)).Post("/orders", s.handleCreate)
	r.Get("/orders", s.handleList)
	r.Get("/orders/{id}", s.handleGet)
	r.Post("/orders/{id}/status", s.handleStatus)
	r.Get("/restaurants", s.handleRestaurants)
}

type orderResponse struct {
	ID            uuid.UUID       `json:"id"`
	Status        string          `json:"status"`
	Total         money.Money     `json:"total"`
	PaymentStatus string          `json:"payment_status"`
	CustomerID    uuid.UUID       `json:"customer_id"`
	RestaurantID  uuid.UUID       `json:"restaurant_id"`
	RiderID       *uuid.UUID      `json:"rider_id"`
	BatchedWith   *uuid.UUID      `json:"batched_with"`
	Items         json.RawMessage `json:"items"`
	Pickup        geo.Point       `json:"pickup"`
	Dropoff       geo.Point       `json:"dropoff"`
	PlacedAt      time.Time       `json:"placed_at"`
	AcceptedAt    *time.Time      `json:"accepted_at"`
	ReadyAt       *time.Time      `json:"ready_at"`
	PickedUpAt    *time.Time      `json:"picked_up_at"`
	DeliveredAt   *time.Time      `json:"delivered_at"`
	CancelledAt   *time.Time      `json:"cancelled_at"`
	PromisedAt    *time.Time      `json:"promised_at"`
}

type liveOrderResponse struct {
	orderResponse
	Live
}

func toResponse(o dbgen.Order) orderResponse {
	return orderResponse{
		ID: o.ID, Status: o.Status, Total: o.Total, PaymentStatus: o.PaymentStatus,
		CustomerID: o.CustomerID, RestaurantID: o.RestaurantID, RiderID: o.RiderID, BatchedWith: o.BatchedWith, Items: o.Items,
		Pickup:   geo.Point{Lat: o.PickupLat, Lng: o.PickupLng},
		Dropoff:  geo.Point{Lat: o.DropLat, Lng: o.DropLng},
		PlacedAt: o.PlacedAt, AcceptedAt: o.AcceptedAt, ReadyAt: o.ReadyAt,
		PickedUpAt: o.PickedUpAt, DeliveredAt: o.DeliveredAt, CancelledAt: o.CancelledAt, PromisedAt: o.PromisedAt,
	}
}

// actorFrom returns the caller. These routes all sit behind Authenticate.
func actorFrom(r *http.Request) Actor {
	p, _ := auth.PrincipalFrom(r.Context())
	return Actor{Role: p.Role, ID: p.ID}
}

// orderID reads the {id} of the path. An id that isn't a UUID can't exist.
func orderID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !validKey(key) {
		respond.Error(ctx, w, errKeyRequired)
		return
	}
	body, err := respond.ReadBody(w, r, respond.MaxBodyBytes)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	order, replayed, err := s.create(ctx, actorFrom(r).ID, key, body)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	respond.JSON(ctx, w, http.StatusCreated, toResponse(order))
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := orderID(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	order, err := dbgen.New(s.pool).GetOrder(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = ErrNotFound
	case err != nil:
		err = fmt.Errorf("load order: %w", err)
	case !owns(order, actorFrom(r)):
		err = auth.ErrNotYours
	}
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	live, err := s.cfg.Live(ctx, order)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, liveOrderResponse{toResponse(order), live})
}

type listResponse struct {
	Orders     []orderResponse `json:"orders"`
	NextCursor *string         `json:"next_cursor"`
}

// handleList returns the caller's own orders, and every order to an admin.
func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	want, err := page.Parse(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	filter := dbgen.ListOrdersParams{BeforeAt: want.Before, BeforeID: want.BeforeID, MaxRows: want.MaxRows()}
	switch actor := actorFrom(r); actor.Role {
	case auth.Customer:
		filter.CustomerID = &actor.ID
	case auth.Restaurant:
		filter.RestaurantID = &actor.ID
	case auth.Rider:
		filter.RiderID = &actor.ID
	case auth.Admin:
	default:
		respond.Error(ctx, w, auth.ErrNotYours)
		return
	}
	rows, err := dbgen.New(s.pool).ListOrders(ctx, filter)
	if err != nil {
		respond.Error(ctx, w, fmt.Errorf("list orders: %w", err))
		return
	}
	rows, next := page.Cut(want, rows, func(o dbgen.Order) (time.Time, uuid.UUID) { return o.PlacedAt, o.ID })
	out := listResponse{Orders: make([]orderResponse, len(rows)), NextCursor: next}
	for i, o := range rows {
		out.Orders[i] = toResponse(o)
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}

type statusRequest struct {
	Status string `json:"status"`
}

func (s *Service) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := orderID(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	var in statusRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	to := Status(strings.ToUpper(strings.TrimSpace(in.Status)))
	if !to.Valid() {
		respond.Error(ctx, w, respond.Fields{
			"status": "must be PLACED, ACCEPTED, READY, PICKED_UP, DELIVERED or CANCELLED",
		}.Err())
		return
	}
	var change Change
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		change, err = Transition(ctx, tx, id, to, actorFrom(r))
		return err
	})
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	s.cfg.Changed(ctx, id)
	if to == Ready {
		s.cfg.Nudge() // only now can a worker see the job
	}
	if change.Revoked != nil {
		LogOffer(ctx, slog.Default(), change.Order, *change.Revoked)
	}
	respond.JSON(ctx, w, http.StatusOK, toResponse(change.Order))
}

type restaurantResponse struct {
	ID          uuid.UUID       `json:"id"`
	Name        string          `json:"name"`
	Location    geo.Point       `json:"location"`
	PrepMinutes int32           `json:"prep_minutes"`
	Menu        json.RawMessage `json:"menu"`
}

type restaurantsResponse struct {
	Restaurants []restaurantResponse `json:"restaurants"`
	NextCursor  *string              `json:"next_cursor"`
}

func (s *Service) handleRestaurants(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	want, err := page.Parse(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	rows, err := dbgen.New(s.pool).ListRestaurants(ctx, dbgen.ListRestaurantsParams{
		BeforeAt: want.Before, BeforeID: want.BeforeID, MaxRows: want.MaxRows(),
	})
	if err != nil {
		respond.Error(ctx, w, fmt.Errorf("list restaurants: %w", err))
		return
	}
	rows, next := page.Cut(want, rows, func(o dbgen.ListRestaurantsRow) (time.Time, uuid.UUID) { return o.CreatedAt, o.ID })
	out := restaurantsResponse{Restaurants: make([]restaurantResponse, len(rows)), NextCursor: next}
	for i, o := range rows {
		out.Restaurants[i] = restaurantResponse{
			ID: o.ID, Name: o.Name, Location: geo.Point{Lat: o.Lat, Lng: o.Lng}, PrepMinutes: o.PrepMinutes, Menu: o.Menu,
		}
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}
