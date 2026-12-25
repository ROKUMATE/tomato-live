package orders

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// AddOfferEvent appends what happened to an offer to the order's timeline.
func AddOfferEvent(ctx context.Context, tx pgx.Tx, kind string, offer dbgen.Offer, actor Actor) error {
	data, err := json.Marshal(struct {
		OfferID   uuid.UUID `json:"offer_id"`
		RiderID   uuid.UUID `json:"rider_id"`
		DistanceM int       `json:"distance_m"`
		OfferedAt time.Time `json:"offered_at"`
	}{offer.ID, offer.RiderID, int(math.Round(offer.DistanceM)), offer.CreatedAt})
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	return AddEvent(ctx, tx, offer.OrderID, kind, "", "", actor, data)
}

// LogOffer writes one line per outcome of an offer. Call it after the commit.
// The wait is the time from READY to that outcome.
func LogOffer(ctx context.Context, log *slog.Logger, order dbgen.Order, offer dbgen.Offer) {
	outcome, at := strings.ToLower(offer.Status), offer.CreatedAt
	switch {
	case offer.Status == "PENDING":
		outcome = "made"
	case offer.RespondedAt != nil:
		at = *offer.RespondedAt
	default:
		at = offer.ExpiresAt
	}
	var wait time.Duration
	if order.ReadyAt != nil {
		wait = at.Sub(*order.ReadyAt)
	}
	attrs := []any{
		"order_id", order.ID, "rider_id", offer.RiderID, "offer_id", offer.ID,
		"distance_m", int(math.Round(offer.DistanceM)), "wait_ms", wait.Milliseconds(),
	}
	if offer.BatchedWith != nil {
		attrs = append(attrs, "batched_with", *offer.BatchedWith)
	}
	if offer.Surge && offer.SurgeRatio != nil {
		attrs = append(attrs, "surge_ratio", *offer.SurgeRatio)
	}
	log.InfoContext(ctx, "offer "+outcome, attrs...)
}
