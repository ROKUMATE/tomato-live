// Package evalhooks serves /api/eval/actors, which gives the judges' tests a
// city full of accounts, and /api/eval/viewer, which lets the demo look at ops.
// Anyone can call them, so they exist only in EVAL_MODE.
package evalhooks

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/lenient"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
)

const (
	maxActors        = 1000
	defaultCapacity  = 2
	maxCapacity      = 10
	riderRadius      = 1000.0 // metres from "near"
	restaurantRadius = 1000.0
	customerRadius   = 3000.0
	minPrepMinutes   = 8
	maxPrepMinutes   = 20
	// Beyond this latitude "within 1 km" stops making sense, and Redis GEO stops.
	maxLatitude = 85
)

// Service creates actors.
type Service struct {
	pool      *pgxpool.Pool
	tokens    *auth.Tokens
	locations *riders.Store
}

// NewService returns a Service whose actors get tokens from tokens, and whose
// riders are placed in locations.
func NewService(pool *pgxpool.Pool, tokens *auth.Tokens, locations *riders.Store) *Service {
	return &Service{pool: pool, tokens: tokens, locations: locations}
}

type actorsRequest struct {
	Riders        lenient.Int  `json:"riders"`
	Restaurants   lenient.Int  `json:"restaurants"`
	Customers     lenient.Int  `json:"customers"`
	Near          *geo.Input   `json:"near"`
	RiderCapacity *lenient.Int `json:"rider_capacity"`
}

type actor struct {
	ID    uuid.UUID `json:"id"`
	Token string    `json:"token"`
}

type riderActor struct {
	actor
	Capacity int32 `json:"capacity"`
}

type actorsResponse struct {
	Riders      []riderActor `json:"riders"`
	Restaurants []actor      `json:"restaurants"`
	Customers   []actor      `json:"customers"`
}

func (in actorsRequest) validate() (near geo.Point, capacity int32, err error) {
	problems := respond.Fields{}
	for name, n := range map[string]lenient.Int{"riders": in.Riders, "restaurants": in.Restaurants, "customers": in.Customers} {
		if n < 0 || n > maxActors {
			problems[name] = fmt.Sprintf("must be a whole number between 0 and %d", maxActors)
		}
	}
	if in.Near == nil {
		problems["near"] = "must be an object with lat and lng"
	} else if near = in.Near.Point("near", problems); near.Lat < -maxLatitude || near.Lat > maxLatitude {
		problems["near.lat"] = fmt.Sprintf("must be between -%d and %d", maxLatitude, maxLatitude)
	}
	capacity = defaultCapacity
	if c := in.RiderCapacity; c != nil {
		if *c < 1 || *c > maxCapacity {
			problems["rider_capacity"] = fmt.Sprintf("must be a whole number between 1 and %d", maxCapacity)
		} else {
			capacity = int32(*c)
		}
	}
	return near, capacity, problems.Err()
}

// CreateActors handles POST /api/eval/actors.
func (s *Service) CreateActors(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in actorsRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	near, capacity, err := in.validate()
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	out, err := s.create(ctx, in, near, capacity)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusCreated, out)
}

func (s *Service) create(ctx context.Context, in actorsRequest, near geo.Point, capacity int32) (actorsResponse, error) {
	out := actorsResponse{
		Riders:      make([]riderActor, in.Riders),
		Restaurants: make([]actor, in.Restaurants),
		Customers:   make([]actor, in.Customers),
	}
	batch := uuid.New() // keeps this test run apart from the others, see dispatch
	users := make([]dbgen.CopyUsersParams, 0, in.Riders+in.Restaurants+in.Customers)
	newActor := func(role auth.Role, name string) (actor, error) {
		id := uuid.New()
		users = append(users, dbgen.CopyUsersParams{ID: id, Role: string(role), Name: name, EvalBatch: &batch})
		token, _, err := s.tokens.Issue(auth.Principal{ID: id, Role: role})
		return actor{ID: id, Token: token}, err
	}

	var err error
	couriers := make([]dbgen.CopyRidersParams, in.Riders)
	places := make(map[uuid.UUID]geo.Point, in.Riders)
	for i := range couriers {
		a, err := newActor(auth.Rider, fmt.Sprintf("Rider %d", i+1))
		if err != nil {
			return out, err
		}
		out.Riders[i] = riderActor{actor: a, Capacity: capacity}
		couriers[i] = dbgen.CopyRidersParams{ID: a.ID, Capacity: capacity}
		places[a.ID] = near.RandomWithin(riderRadius)
	}
	restaurants := make([]dbgen.CopyRestaurantsParams, in.Restaurants)
	for i := range restaurants {
		kitchen := kitchens[i%len(kitchens)]
		name := kitchen.name
		if n := i / len(kitchens); n > 0 {
			name = fmt.Sprintf("%s %d", name, n+1)
		}
		if out.Restaurants[i], err = newActor(auth.Restaurant, name); err != nil {
			return out, err
		}
		dishes, err := kitchen.menu.Encode()
		if err != nil {
			return out, fmt.Errorf("encode menu: %w", err)
		}
		at := near.RandomWithin(restaurantRadius)
		restaurants[i] = dbgen.CopyRestaurantsParams{
			ID: out.Restaurants[i].ID, Lat: at.Lat, Lng: at.Lng, Menu: dishes,
			PrepMinutes: minPrepMinutes + rand.Int32N(maxPrepMinutes-minPrepMinutes+1), //nolint:gosec // test data
		}
	}
	customers := make([]dbgen.CopyCustomersParams, in.Customers)
	for i := range customers {
		if out.Customers[i], err = newActor(auth.Customer, fmt.Sprintf("Customer %d", i+1)); err != nil {
			return out, err
		}
		at := near.RandomWithin(customerRadius)
		customers[i] = dbgen.CopyCustomersParams{ID: out.Customers[i].ID, Lat: at.Lat, Lng: at.Lng}
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if _, err := q.CopyUsers(ctx, users); err != nil { // the others refer to it
			return err
		}
		if _, err := q.CopyRiders(ctx, couriers); err != nil {
			return err
		}
		if _, err := q.CopyRestaurants(ctx, restaurants); err != nil {
			return err
		}
		_, err := q.CopyCustomers(ctx, customers)
		return err
	})
	if err != nil {
		return out, fmt.Errorf("create actors: %w", err)
	}

	// Nobody tells the tests where the riders are, so riders who never ping must
	// still get offers.
	if err := s.locations.Seed(ctx, places); err != nil {
		if respond.HungUp(ctx, err) {
			return out, err
		}
		slog.WarnContext(ctx, "could not place the new riders", "error", err)
		return out, riders.ErrStoreDown
	}
	return out, nil
}
