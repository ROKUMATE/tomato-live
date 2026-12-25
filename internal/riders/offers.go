package riders

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// The answers a rider can give: values of offers.status.
const (
	accepted = "ACCEPTED"
	declined = "DECLINED"
)

var (
	errOfferNotFound = respond.NewError(http.StatusNotFound, "OFFER_NOT_FOUND",
		"This rider has no offer with this id")
	errOfferExpired = respond.NewError(http.StatusConflict, "OFFER_EXPIRED",
		"The time to answer this offer has run out")
	errOfferNotAvailable = respond.NewError(http.StatusConflict, "OFFER_NOT_AVAILABLE",
		"This offer has been answered already, or the order was cancelled")
)

type offerResponse struct {
	OfferID   uuid.UUID `json:"offer_id"`
	OrderID   uuid.UUID `json:"order_id"`
	ExpiresAt time.Time `json:"expires_at"`
	DistanceM int       `json:"distance_m"`
	// RestaurantName is where the rider goes first.
	RestaurantName string `json:"restaurant_name"`

	Pickup  geo.Point `json:"pickup"`
	Dropoff geo.Point `json:"dropoff"`
	// BatchedWith is the order that the rider can fetch on the same way.
	BatchedWith *uuid.UUID `json:"batched_with"`
	// Surge says that riders were scarce around the restaurant when the offer was
	// made. SurgeRatio is how many orders waited there per free slot.
	Surge      bool     `json:"surge"`
	SurgeRatio *float64 `json:"surge_ratio"`
}

type offersResponse struct {
	Offers []offerResponse `json:"offers"`
}

// handleOffers lists the offers the rider can still answer.
func (s *Service) handleOffers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := dbgen.New(s.pool).ListRiderOffers(ctx, riderID(r))
	if err != nil {
		respond.Error(ctx, w, fmt.Errorf("list offers: %w", err))
		return
	}
	out := offersResponse{Offers: make([]offerResponse, len(rows))}
	for i, o := range rows {
		out.Offers[i] = offerResponse{
			OfferID: o.ID, OrderID: o.OrderID, ExpiresAt: o.ExpiresAt, DistanceM: int(math.Round(o.DistanceM)),
			RestaurantName: o.RestaurantName,
			Pickup:         geo.Point{Lat: o.PickupLat, Lng: o.PickupLng},
			Dropoff:        geo.Point{Lat: o.DropLat, Lng: o.DropLng}, BatchedWith: o.BatchedWith,
			Surge: o.Surge, SurgeRatio: o.SurgeRatio,
		}
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}

type answerResponse struct {
	OfferID    uuid.UUID  `json:"offer_id"`
	OrderID    uuid.UUID  `json:"order_id"`
	Status     string     `json:"status"`
	AnsweredAt *time.Time `json:"answered_at"`
}

// handleAnswer accepts or declines an offer.
func (s *Service) handleAnswer(answer string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		offerID, err := uuid.Parse(chi.URLParam(r, "offerId"))
		if err != nil {
			respond.Error(ctx, w, errOfferNotFound) // it can't exist
			return
		}
		p, _ := auth.PrincipalFrom(ctx)
		offer, err := s.answer(ctx, riderID(r), offerID, answer, orders.Actor{Role: p.Role, ID: p.ID})
		if err != nil {
			respond.Error(ctx, w, err)
			return
		}
		respond.JSON(ctx, w, http.StatusOK, answerResponse{
			OfferID: offer.ID, OrderID: offer.OrderID, Status: offer.Status, AnsweredAt: offer.RespondedAt,
		})
	}
}

// answer closes a pending offer in one transaction: ARCHITECTURE section 7. The
// order lock puts it before or after an expiry, a cancellation or another
// answer, never in between. Giving the same answer twice is not an error, because
// phones retry.
func (s *Service) answer(ctx context.Context, rider, offerID uuid.UUID, answer string, actor orders.Actor) (dbgen.Offer, error) {
	var order dbgen.Order
	var offer dbgen.Offer
	repeated := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		key := dbgen.GetRiderOfferParams{ID: offerID, RiderID: rider}
		found, err := q.GetRiderOffer(ctx, key) // locks nothing, only tells which order to lock
		if errors.Is(err, pgx.ErrNoRows) {
			return errOfferNotFound
		}
		if err != nil {
			return fmt.Errorf("load offer: %w", err)
		}
		if order, err = orders.Lock(ctx, tx, found.OrderID); err != nil {
			return err
		}
		offer, err = q.AnswerOffer(ctx, dbgen.AnswerOfferParams{ID: offerID, RiderID: rider, Status: answer})
		if errors.Is(err, pgx.ErrNoRows) {
			// Too late, or answered already. Under the lock this can't change any more.
			if offer, err = q.GetRiderOffer(ctx, key); err != nil {
				return fmt.Errorf("load offer: %w", err)
			}
			repeated = true
			return refusal(offer, answer)
		}
		if err != nil {
			return fmt.Errorf("answer offer: %w", err)
		}
		if answer == accepted {
			return assign(ctx, tx, offer, actor)
		}
		return release(ctx, tx, offer, actor)
	})
	if err != nil {
		return dbgen.Offer{}, err
	}
	if !repeated {
		s.store.OrderChanged(ctx, order.ID)
		orders.LogOffer(ctx, slog.Default(), order, offer)
		if answer == declined {
			s.nudge()
		}
	}
	return offer, nil
}

// refusal says why a closed offer can't be answered, or nil when it already has
// this answer.
func refusal(offer dbgen.Offer, answer string) error {
	switch offer.Status {
	case answer:
		return nil
	case "EXPIRED", "PENDING": // pending but not answerable: no worker has expired it yet
		return errOfferExpired
	default:
		return errOfferNotAvailable
	}
}

// assign gives the order to the rider. Their slot was reserved with the offer.
func assign(ctx context.Context, tx pgx.Tx, offer dbgen.Offer, actor orders.Actor) error {
	assigned, err := dbgen.New(tx).AssignRider(ctx, dbgen.AssignRiderParams{
		ID: offer.OrderID, RiderID: &offer.RiderID, BatchedWith: offer.BatchedWith, RiderAssignedAt: offer.RespondedAt,
	})
	if err != nil {
		return fmt.Errorf("assign rider: %w", err)
	}
	if assigned != 1 {
		// A pending offer means a READY order without a rider, so this is a bug.
		return fmt.Errorf("order %s has a pending offer but can't be assigned", offer.OrderID)
	}
	return orders.AddOfferEvent(ctx, tx, orders.EventRiderAssigned, offer, actor)
}

// release gives the rider the slot back, and makes the order due for dispatch.
func release(ctx context.Context, tx pgx.Tx, offer dbgen.Offer, actor orders.Actor) error {
	q := dbgen.New(tx)
	if err := q.ReleaseRiderSlot(ctx, offer.RiderID); err != nil {
		return fmt.Errorf("release slot: %w", err)
	}
	if err := q.RunJobNow(ctx, offer.OrderID); err != nil {
		return fmt.Errorf("reschedule job: %w", err)
	}
	return orders.AddOfferEvent(ctx, tx, orders.EventOfferDeclined, offer, actor)
}
