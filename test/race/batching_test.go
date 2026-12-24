package race

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// While a rider is offered and accepts the second order of a pair, the first one is
// cancelled or delivered. The two never lock each other's order, so there is no
// deadlock. A foreign key on batched_with would bring one.
func TestBatchWhileTheFirstOrderEnds(t *testing.T) {
	if !batching {
		t.Skip("batching is off")
	}
	const pairs, rounds = 20, 6
	w := newWorld(t, options{workers: 10, offerTTL: 10 * time.Second})
	w.start()
	inParallel(pairs, func(i int) {
		// Far from each other, so that every pair has a rider of its own.
		here := north(float64(i) * 20_000)
		restaurant, rider := w.restaurant(here), w.rider(2)
		for round := range rounds {
			w.ping(rider, here)
			orders := w.accepted(restaurant, 2)
			first, second := orders[0], orders[1]
			w.markReady(first, restaurant)
			w.assertAccept(rider, w.waitForOffer(rider, first, 10*time.Second).OfferID, http.StatusOK, "")

			var both sync.WaitGroup
			end := func() {
				if round%2 == 0 {
					w.setStatus(first, "CANCELLED", restaurant.Token)
					return
				}
				w.setStatus(first, "PICKED_UP", rider.Token)
				w.setStatus(first, "DELIVERED", rider.Token)
			}
			if round%3 == 0 { // at the same time as the offer is made
				both.Go(end)
			}
			w.markReady(second, restaurant)
			o := w.waitForOffer(rider, second, 10*time.Second)
			if round%3 != 0 { // at the same time as it is accepted
				both.Go(end)
			}
			w.assertAccept(rider, o.OfferID, http.StatusOK, "")
			both.Wait()
			for _, status := range []string{"PICKED_UP", "DELIVERED"} {
				if code := w.setStatus(second, status, rider.Token); code != http.StatusOK {
					t.Errorf("%s: got %d", status, code)
				}
			}
		}
	})
	w.assertInvariants()
	w.assertNoErrorsLogged()
	batched := w.assertBatches()
	if open := scan[int](w, `SELECT count(*) FROM orders WHERE status NOT IN ('DELIVERED', 'CANCELLED')`); open != 0 {
		t.Errorf("%d orders are not finished", open)
	}
	if n := w.deadlocks(); n != 0 {
		t.Errorf("Postgres saw %d deadlocks", n)
	}
	t.Logf("%d of %d second orders were batched", batched, pairs*rounds)
	if batched < pairs*rounds/2 {
		t.Error("too few pairs to prove anything")
	}
}

// Two orders of one restaurant become READY in the same moment, over and over, and
// there is one rider with one slot who already has an order there. Batching wants
// both on that rider, and the guard lets one in.
func TestOneSlotForTwoOrdersOfARestaurant(t *testing.T) {
	if !batching {
		t.Skip("batching is off")
	}
	const places = 20
	w := newWorld(t, options{workers: 10, offerTTL: 10 * time.Second})
	w.start()
	stopMonitor := w.monitor()
	inParallel(places, func(i int) {
		here := north(float64(i) * 20_000)
		restaurant, courier := w.restaurant(here), w.rider(2)
		w.ping(courier, here)
		orders := w.accepted(restaurant, 3)
		w.markReady(orders[0], restaurant)
		w.assertAccept(courier, w.waitForOffer(courier, orders[0], 10*time.Second).OfferID, http.StatusOK, "")
		inParallel(2, func(j int) { w.markReady(orders[j+1], restaurant) })

		var got []offer
		for deadline := time.Now().Add(10 * time.Second); len(got) == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			got = w.offers(courier)
		}
		time.Sleep(200 * time.Millisecond) // for a second one, which would be wrong
		if got = w.offers(courier); len(got) != 1 {
			t.Errorf("the rider has %d offers for one slot", len(got))
			return
		}
		if mate := scan[*uuid.UUID](w, `SELECT batched_with FROM offers WHERE id = $1`, got[0].OfferID); mate == nil || *mate != orders[0] {
			t.Errorf("the offer is batched with %v", mate)
		}
	})
	stopMonitor()
	w.assertInvariants()
	w.assertNoErrorsLogged()
	w.assertBatches()
}
