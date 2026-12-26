package httpapi_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
)

// signature is written from the brief, not taken from the code under test.
func signature(secret string, at time.Time, body string) string {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(h, "%d.%s", at.Unix(), body)
	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(h.Sum(nil)))
}

func paymentEvent(id string, orderID any, amount string) string {
	return fmt.Sprintf(`{"id":%q,"type":"payment.succeeded","data":{"order_id":"%v","amount":%s}}`, id, orderID, amount)
}

// webhook posts body with the given X-Signature. It may run in any goroutine.
func (a *api) webhook(t *testing.T, body, header string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/payments/webhook", strings.NewReader(body))
	if header != "" {
		req.Header.Set("X-Signature", header)
	}
	rec := httptest.NewRecorder()
	a.router.ServeHTTP(rec, req)
	return rec
}

func (a *api) signedWebhook(t *testing.T, body string) *httptest.ResponseRecorder {
	return a.webhook(t, body, signature(webhookSecret, time.Now(), body))
}

type webhookResult struct{ Received, Duplicate bool }

// pay sends a correct payment for o.
func (a *api) pay(t *testing.T, eventID string, o order, status int) {
	t.Helper()
	decode[webhookResult](t, a.signedWebhook(t, paymentEvent(eventID, o.ID, o.Total.String())), status)
}

// assertPaid checks an order's state and how many payment events are stored.
func (a *api) assertPaid(t *testing.T, id uuid.UUID, status, payment string, events int) {
	t.Helper()
	if s := scan[string](t, a, `SELECT status || ' ' || payment_status FROM orders WHERE id = $1`, id); s != status+" "+payment {
		t.Errorf("the order is %s, want %s %s", s, status, payment)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM payment_events WHERE order_id = $1`, id); n != events {
		t.Errorf("%d payment events, want %d", n, events)
	}
}

func TestWebhookRejects(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	now := time.Now()
	good := paymentEvent("evt_1", o.ID, "240")

	tests := []struct {
		name, body, header string
		status             int
		code               string
	}{
		{"forged signature", good, signature("whsec_wrong", now, good), 401, "INVALID_SIGNATURE"},
		{"changed body", strings.Replace(good, "240", "1", 1), signature(webhookSecret, now, good), 401, "INVALID_SIGNATURE"},
		{"missing header", good, "", 401, "INVALID_SIGNATURE"},
		{"10 minutes old", good, signature(webhookSecret, now.Add(-10*time.Minute), good), 401, "SIGNATURE_EXPIRED"},
		{"10 minutes ahead", good, signature(webhookSecret, now.Add(10*time.Minute), good), 401, "SIGNATURE_EXPIRED"},
	}
	signed := func(name, body string, status int, code string) {
		tests = append(tests, struct {
			name, body, header string
			status             int
			code               string
		}{name, body, signature(webhookSecret, now, body), status, code})
	}
	signed("wrong amount", paymentEvent("evt_1", o.ID, "239.99"), 422, "AMOUNT_MISMATCH")
	signed("unknown order", paymentEvent("evt_1", uuid.New(), "240"), 404, "ORDER_NOT_FOUND")
	signed("order id is not a uuid", paymentEvent("evt_1", "42", "240"), 404, "ORDER_NOT_FOUND")
	signed("3 decimals", paymentEvent("evt_1", o.ID, "240.001"), 400, "VALIDATION_FAILED")
	signed("amount that is not a number", strings.Replace(good, "240", `"null"`, 1), 400, "VALIDATION_FAILED")
	signed("wrong amount as text", strings.Replace(good, "240", `"239.99"`, 1), 422, "AMOUNT_MISMATCH")
	signed("paise", paymentEvent("evt_1", o.ID, "24000"), 422, "AMOUNT_MISMATCH")
	signed("no type", strings.Replace(good, `"type"`, `"kind"`, 1), 400, "VALIDATION_FAILED")
	signed("empty object", `{}`, 400, "VALIDATION_FAILED")
	signed("event id that is no text", strings.Replace(good, `"evt_1"`, `{}`, 1), 400, "VALIDATION_FAILED")
	signed("no event id", paymentEvent("", o.ID, "240"), 400, "VALIDATION_FAILED")
	signed("not json", "{", 400, "MALFORMED_JSON")
	signed("over 64 KB", good+strings.Repeat(" ", 64<<10), 413, "BODY_TOO_LARGE")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertError(t, a.webhook(t, tt.body, tt.header), tt.status, tt.code)
			a.assertPaid(t, o.ID, "PLACED", "PENDING", 0)
		})
	}
	// The same event, signed properly, still works after all of that.
	a.pay(t, "evt_1", o, http.StatusOK)
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
}

func TestWebhookIgnoresOtherEventTypes(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	for _, body := range []string{
		strings.Replace(paymentEvent("evt_1", o.ID, "240"), "succeeded", "failed", 1),
		`{"id":"evt_2","type":"customer.created","data":{"anything":[1]}}`,
		`{"id":"evt_3","type":"customer.created","data":[1]}`,
		`{"id":4,"type":"payout.paid","data":{"order_id":42}}`,
	} {
		if got := decode[webhookResult](t, a.signedWebhook(t, body), http.StatusOK); !got.Received {
			t.Errorf("got %+v", got)
		}
	}
	a.assertPaid(t, o.ID, "PLACED", "PENDING", 0)
}

// Some clients put quotes around every number, or none around an id.
func TestWebhookReadsTextAndNumbersAlike(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	body := strings.NewReplacer(`"evt_1"`, `42`, `240`, `"240.00"`).Replace(paymentEvent("evt_1", o.ID, "240"))
	if got := decode[webhookResult](t, a.signedWebhook(t, body), http.StatusOK); got.Duplicate {
		t.Error("the first event is called a duplicate")
	}
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
	if got := decode[webhookResult](t, a.signedWebhook(t, paymentEvent("42", o.ID, "240")), http.StatusOK); !got.Duplicate {
		t.Error("42 and \"42\" are two events")
	}
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
}

func TestCorrectedEventMayReuseItsID(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	assertError(t, a.signedWebhook(t, paymentEvent("evt_1", o.ID, "24")), http.StatusUnprocessableEntity, "AMOUNT_MISMATCH")
	if got := decode[webhookResult](t, a.signedWebhook(t, paymentEvent("evt_1", o.ID, "240.00")), http.StatusOK); got.Duplicate {
		t.Error("the corrected event was taken for a duplicate")
	}
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
}

func TestSecondPaymentOfAPaidOrderChangesNothing(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	a.pay(t, "evt_1", o, http.StatusOK)
	before := scan[int](t, a, `SELECT count(*) FROM order_events`)
	a.pay(t, "evt_2", o, http.StatusOK)
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 2)
	if after := scan[int](t, a, `SELECT count(*) FROM order_events`); after != before {
		t.Errorf("%d order events were added", after-before)
	}
}

func TestPaymentForACancelledOrderIsRefundDue(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	decode[order](t, a.setStatus(t, o.ID, "CANCELLED", c.Customers[0].Token), http.StatusOK)
	a.assertPaid(t, o.ID, "CANCELLED", "PENDING", 0)
	a.pay(t, "evt_1", o, http.StatusOK)
	a.assertPaid(t, o.ID, "CANCELLED", "REFUND_DUE", 1)
}

func TestSameEventInParallelCountsOnce(t *testing.T) {
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	body := paymentEvent("evt_1", o.ID, "240")
	responses := make([]*httptest.ResponseRecorder, 20)
	inParallel(len(responses), func(i int) { responses[i] = a.signedWebhook(t, body) })

	first := 0
	for _, rec := range responses {
		if !decode[webhookResult](t, rec, http.StatusOK).Duplicate {
			first++
		}
	}
	if first != 1 {
		t.Errorf("%d responses say the event was new, want 1", first)
	}
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
	if n := scan[int](t, a, `SELECT count(*) FROM order_events WHERE to_status = 'ACCEPTED'`); n != 1 {
		t.Errorf("%d ACCEPTED events, want 1", n)
	}
}

// With the event inserted before the order is locked, this deadlocks: the
// foreign key gives both transactions a KEY SHARE lock on the order, and then
// each waits for the other to let go before it can have FOR UPDATE.
func TestTwoEventsPerOrderInParallelDoNotDeadlock(t *testing.T) {
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	const n = 60
	bodies := make([]string, 0, 2*n)
	for i := range n {
		o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
		bodies = append(bodies,
			paymentEvent(fmt.Sprintf("evt_%d_a", i), o.ID, "240"), paymentEvent(fmt.Sprintf("evt_%d_b", i), o.ID, "240"))
	}
	responses := make([]*httptest.ResponseRecorder, len(bodies))
	inParallel(len(bodies), func(i int) { responses[i] = a.signedWebhook(t, bodies[i]) })

	failed := 0
	for _, rec := range responses {
		if rec.Code != http.StatusOK {
			failed++
		}
	}
	if failed > 0 {
		t.Errorf("%d of %d webhooks failed", failed, len(bodies))
	}
	if d := scan[int](t, a, `SELECT deadlocks::int FROM pg_stat_database WHERE datname = current_database()`); d != 0 {
		t.Errorf("Postgres reports %d deadlocks", d)
	}
	if got := scan[int](t, a, `SELECT count(*) FROM payment_events`); got != 2*n {
		t.Errorf("%d payment events, want %d", got, 2*n)
	}
	if got := scan[int](t, a, `SELECT count(*) FROM order_events WHERE to_status = 'ACCEPTED'`); got != n {
		t.Errorf("%d ACCEPTED events, want %d", got, n)
	}
}

func TestMockPayDoesNotExistUnlessTurnedOn(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{mockPayOff: true})
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	rec := a.do(t, "POST", "/api/payments/mock/pay", `{"order_id":"`+o.ID.String()+`"}`, c.Customers[0].Token)
	assertError(t, rec, http.StatusNotFound, "NOT_FOUND")
	a.assertPaid(t, o.ID, "PLACED", "PENDING", 0)
	a.pay(t, "evt_1", o, http.StatusOK) // the real webhook does not depend on it
}

func TestMockPay(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 2)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	pay := func(id, token string) *httptest.ResponseRecorder {
		return a.do(t, "POST", "/api/payments/mock/pay", `{"order_id":"`+id+`"}`, token)
	}
	for _, token := range []string{c.Customers[1].Token, c.Restaurants[0].Token, c.Riders[0].Token} {
		assertError(t, pay(o.ID.String(), token), http.StatusForbidden, "NOT_YOURS")
	}
	assertError(t, pay(o.ID.String(), ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, pay(uuid.NewString(), c.Customers[0].Token), http.StatusNotFound, "ORDER_NOT_FOUND")
	assertError(t, pay("1", c.Customers[0].Token), http.StatusBadRequest, "VALIDATION_FAILED")
	a.assertPaid(t, o.ID, "PLACED", "PENDING", 0)

	for i, token := range []string{c.Customers[0].Token, a.token(t, uuid.New(), auth.Admin)} {
		if got := decode[webhookResult](t, pay(o.ID.String(), token), http.StatusOK); got.Duplicate != (i == 1) {
			t.Errorf("payment %d: duplicate is %v", i+1, got.Duplicate)
		}
	}
	a.assertPaid(t, o.ID, "ACCEPTED", "PAID", 1)
}
