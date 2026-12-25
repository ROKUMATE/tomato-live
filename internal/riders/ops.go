package riders

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// maxOpsRiders is how many riders one answer holds.
const maxOpsRiders = 2000

type opsRider struct {
	ID uuid.UUID `json:"id"`
	// Name is what they registered with. A position is null when nobody knows it: Redis
	// keeps the last one of a silent rider for an hour.
	Name      string     `json:"name"`
	Lat       *float64   `json:"lat"`
	Lng       *float64   `json:"lng"`
	UpdatedAt *time.Time `json:"updated_at"`
	Online    bool       `json:"online"`
	Load      int32      `json:"load"` // orders and open offers
	Capacity  int32      `json:"capacity"`
}

type opsRidersResponse struct {
	Riders   []opsRider `json:"riders"`
	Complete bool       `json:"complete"` // false when there are more than maxOpsRiders
}

// handleOpsRiders lists every rider who is online, and those offline who still have an
// order that is no leftover. A viewer sees only test accounts.
func (s *Service) handleOpsRiders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, _ := auth.PrincipalFrom(ctx)
	out, err := s.opsRiders(ctx, caller.Role == auth.Viewer)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}

func (s *Service) opsRiders(ctx context.Context, onlyEval bool) (opsRidersResponse, error) {
	var none opsRidersResponse
	online, err := s.store.Online(ctx)
	if err != nil {
		return none, storeDown(ctx, err)
	}
	rows, err := dbgen.New(s.pool).ListOpsRiders(ctx, dbgen.ListOpsRidersParams{
		Online: slices.Collect(maps.Keys(online)), OnlyEval: onlyEval, MaxRows: maxOpsRiders + 1,
		LeftoverSeconds: orders.LeftoverAfter.Seconds(),
	})
	if err != nil {
		return none, fmt.Errorf("list riders: %w", err)
	}
	out := opsRidersResponse{Complete: len(rows) <= maxOpsRiders}
	rows = rows[:min(len(rows), maxOpsRiders)]
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	at, err := s.store.Positions(ctx, ids...)
	if err != nil {
		return none, storeDown(ctx, err)
	}
	out.Riders = make([]opsRider, len(rows))
	for i, row := range rows {
		_, isOnline := online[row.ID]
		out.Riders[i] = opsRider{ID: row.ID, Name: row.Name, Online: isOnline, Load: row.Load, Capacity: row.Capacity}
		if p := at[row.ID]; p != nil {
			out.Riders[i].Lat, out.Riders[i].Lng, out.Riders[i].UpdatedAt = &p.At.Lat, &p.At.Lng, &p.SeenAt
		}
	}
	return out, nil
}

// storeDown turns an error of the store into a 503, unless the caller hung up.
func storeDown(ctx context.Context, err error) error {
	if respond.HungUp(ctx, err) {
		return err
	}
	slog.WarnContext(ctx, "could not read where riders are", "error", err)
	return ErrStoreDown
}
