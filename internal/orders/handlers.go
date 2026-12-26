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
	// StopsBefore counts what the riders deliver before each of these orders. Orders
	// without a rider and finished ones are left out. The number of queries doesn't
	// depend on how many orders there are.
	StopsBefore func(ctx context.Context, list []dbgen.Order) (map[uuid.UUID]int, error)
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
	ID             uuid.UUID       `json:"id"`
	Status         string          `json:"status"`
	Total          money.Money     `json:"total"`
	PaymentStatus  string          `json:"payment_status"`
	CustomerID     uuid.UUID       `json:"customer_id"`
	RestaurantID   uuid.UUID       `json:"restaurant_id"`
	RestaurantName string          `json:"restaurant_name"`
	RiderID        *uuid.UUID      `json:"rider_id"`
	RiderName      *string         `json:"rider_name"`
	BatchedWith    *uuid.UUID      `json:"batched_with"`
	StopsBefore    *int            `json:"stops_before"`
	Items          json.RawMessage `json:"items"`
	Pickup         geo.Point       `json:"pickup"`
	Dropoff        geo.Point       `json:"dropoff"`
	PrepMinutes    *int32          `json:"prep_minutes"`
	Steps
}

type liveOrderResponse struct {
	orderResponse
	Live
}

// toResponse needs the names of the order's restaurant and rider, from namesOf.
func toResponse(o dbgen.Order, names map[uuid.UUID]string) orderResponse {
	out := orderResponse{
		ID: o.ID, Status: o.Status, Total: o.Total, PaymentStatus: o.PaymentStatus,
		CustomerID: o.CustomerID, RestaurantID: o.RestaurantID, RestaurantName: names[o.RestaurantID],
		RiderID: o.RiderID, BatchedWith: o.BatchedWith, Items: o.Items,
		Pickup:      geo.Point{Lat: o.PickupLat, Lng: o.PickupLng},
		Dropoff:     geo.Point{Lat: o.DropLat, Lng: o.DropLng},
		PrepMinutes: o.PrepMinutes, Steps: StepsOf(o),
	}
	if o.RiderID != nil {
		out.RiderName = new(names[*o.RiderID])
	}
	return out
}

// namesOf returns the names of the restaurants and riders of these orders, by id. It
// is one query, however many there are.
func namesOf(ctx context.Context, db dbgen.DBTX, list ...dbgen.Order) (map[uuid.UUID]string, error) {
	if len(list) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, 2*len(list))
	for _, o := range list {
		ids = append(ids, o.RestaurantID)
		if o.RiderID != nil {
			ids = append(ids, *o.RiderID)
		}
	}
	rows, err := dbgen.New(db).ListUserNames(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load names: %w", err)
	}
	names := make(map[uuid.UUID]string, len(rows))
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	return names, nil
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
	// Should one of these fail, the order is there already. Its key finds it again.
	out, err := s.describe(ctx, order)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	respond.JSON(ctx, w, http.StatusCreated, out[0])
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
	names, err := namesOf(ctx, s.pool, order)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	out := liveOrderResponse{toResponse(order, names), live}
	out.orderResponse.StopsBefore = live.StopsBefore
	respond.JSON(ctx, w, http.StatusOK, out)
}

// describe turns orders into responses, with a fixed number of queries.
func (s *Service) describe(ctx context.Context, list ...dbgen.Order) ([]orderResponse, error) {
	names, err := namesOf(ctx, s.pool, list...)
	if err != nil {
		return nil, err
	}
	stops, err := s.cfg.StopsBefore(ctx, list)
	if err != nil {
		return nil, err
	}
	out := make([]orderResponse, len(list))
	for i, o := range list {
		out[i] = toResponse(o, names)
		if n, ok := stops[o.ID]; ok {
			out[i].StopsBefore = &n
		}
	}
	return out, nil
}

type listResponse struct {
	Orders     []orderResponse `json:"orders"`
	NextCursor *string         `json:"next_cursor"`
	Leftovers  *int32          `json:"leftovers,omitempty"` // with ?recent=true, how many that left out
}

// statusesOf reads ?status=, which holds one or more statuses with commas between
// them. It returns nil when the client wants all.
func statusesOf(r *http.Request) ([]string, error) {
	var out []string
	for name := range strings.SplitSeq(strings.Join(r.URL.Query()["status"], ","), ",") {
		status := Status(strings.ToUpper(strings.TrimSpace(name)))
		if status == "" {
			continue
		}
		if !status.Valid() {
			return nil, respond.Fields{
				"status": "must be PLACED, ACCEPTED, READY, PICKED_UP, DELIVERED or CANCELLED, with commas between them",
			}.Err()
		}
		out = append(out, string(status))
	}
	return out, nil
}

// handleList returns the caller's own orders, and every order to an admin. A viewer
// sees those that no registered person has to do with.
func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	want, err := page.Parse(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	statuses, err := statusesOf(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	recent, err := RecentOnly(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	filter := dbgen.ListOrdersParams{Statuses: statuses, BeforeAt: want.Before, BeforeID: want.BeforeID, MaxRows: want.MaxRows()}
	switch actor := actorFrom(r); actor.Role {
	case auth.Customer:
		filter.CustomerID = &actor.ID
	case auth.Restaurant:
		filter.RestaurantID = &actor.ID
	case auth.Rider:
		filter.RiderID = &actor.ID
	case auth.Admin:
	case auth.Viewer:
		filter.OnlyEval = true
	default:
		respond.Error(ctx, w, auth.ErrNotYours)
		return
	}
	q := dbgen.New(s.pool)
	var leftovers *int32
	if recent {
		seconds := LeftoverAfter.Seconds()
		filter.LeftoverSeconds = &seconds
		n, err := q.CountLeftovers(ctx, dbgen.CountLeftoversParams{
			CustomerID: filter.CustomerID, RestaurantID: filter.RestaurantID, RiderID: filter.RiderID,
			Statuses: statuses, OnlyEval: filter.OnlyEval, LeftoverSeconds: seconds,
		})
		if err != nil {
			respond.Error(ctx, w, fmt.Errorf("count leftovers: %w", err))
			return
		}
		leftovers = &n
	}
	rows, err := q.ListOrders(ctx, filter)
	if err != nil {
		respond.Error(ctx, w, fmt.Errorf("list orders: %w", err))
		return
	}
	rows, next := page.Cut(want, rows, func(o dbgen.Order) (time.Time, uuid.UUID) { return o.PlacedAt, o.ID })
	list, err := s.describe(ctx, rows...)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, listResponse{Orders: list, NextCursor: next, Leftovers: leftovers})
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
	var names map[uuid.UUID]string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if change, err = Transition(ctx, tx, id, to, actorFrom(r)); err != nil {
			return err
		}
		// In here, so that a failure takes the change back. After the commit we would
		// answer with an error for a change that was made.
		names, err = namesOf(ctx, tx, change.Order)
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
	out := toResponse(change.Order, names)
	if stops, err := s.cfg.StopsBefore(ctx, []dbgen.Order{change.Order}); err != nil {
		slog.WarnContext(ctx, "could not count the stops before an order", "order_id", id, "error", err)
	} else if n, ok := stops[id]; ok {
		out.StopsBefore = &n
	}
	respond.JSON(ctx, w, http.StatusOK, out)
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
