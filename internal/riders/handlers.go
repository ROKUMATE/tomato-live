package riders

import (
	"log/slog"
	"math"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

// ErrStoreDown is the 503 for when Redis does not answer.
var ErrStoreDown = respond.NewError(http.StatusServiceUnavailable, "LOCATION_STORE_UNAVAILABLE",
	"Rider locations are not available right now, try again in a few seconds")

// Service serves the riders' endpoints.
type Service struct {
	pool  *pgxpool.Pool
	store *Store
	nudge func()
}

// NewService returns a Service. It calls nudge when an order is due for dispatch.
func NewService(pool *pgxpool.Pool, store *Store, nudge func()) *Service {
	return &Service{pool: pool, store: store, nudge: nudge}
}

// Routes adds the endpoints to r, which must already require a token.
func (s *Service) Routes(r chi.Router) {
	r.With(auth.RequireRole(auth.Admin, auth.Viewer)).Get("/ops/riders", s.handleOpsRiders)
	r.Route("/riders/{id}", func(r chi.Router) {
		// RequireSelf alone would let a customer in under their own id.
		r.Use(auth.RequireRole(auth.Rider, auth.Admin), auth.RequireSelf("id"))
		r.Post("/location", s.handlePing)
		r.Get("/offers", s.handleOffers)
		r.Post("/offers/{offerId}/accept", s.handleAnswer(accepted))
		r.Post("/offers/{offerId}/decline", s.handleAnswer(declined))
	})
}

// riderID reads the {id} of the path, which RequireSelf has checked.
func riderID(r *http.Request) uuid.UUID {
	id, _ := uuid.Parse(chi.URLParam(r, "id"))
	return id
}

// handlePing never touches Postgres: ARCHITECTURE section 6.
func (s *Service) handlePing(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in geo.Input
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	problems := respond.Fields{}
	at := in.Point("", problems)
	if math.Abs(at.Lat) > maxLatitude {
		problems["lat"] = "must be between -85.05 and 85.05"
	}
	if err := problems.Err(); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	if err := s.store.Ping(ctx, riderID(r), at); err != nil {
		if !respond.HungUp(ctx, err) {
			slog.WarnContext(ctx, "ping lost", "error", err)
			err = ErrStoreDown
		}
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, map[string]string{"status": "ok"})
}
