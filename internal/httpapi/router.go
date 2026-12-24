// Package httpapi builds the router: middleware, health checks, docs and the
// routes of every module.
package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/evalhooks"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/payments"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/support"
	"github.com/ROKUMATE/tomato-live/internal/track"
)

// Deps is what the routes need.
type Deps struct {
	// Version is the commit that is running, for /healthz.
	Version  string
	Auth     *auth.Service
	Orders   *orders.Service
	Payments *payments.Service
	Riders   *riders.Service
	Track    *track.Hub
	Support  *support.Service
	// MockPayments adds the route of the mock payment provider, which lets
	// customers pay without money.
	MockPayments bool
	// Eval is nil outside EVAL_MODE, and then its route does not exist.
	Eval *evalhooks.Service
	// Ready lists the dependencies /readyz checks.
	Ready []Dependency
}

// NewRouter returns the whole API. Every route added here must also be in
// openapi.yaml, or TestEveryRouteIsDocumented fails.
func NewRouter(d Deps) *chi.Mux {
	r := chi.NewRouter()
	r.Use(requestID, accessLog, recoverPanic)
	r.NotFound(notFound)
	r.MethodNotAllowed(methodNotAllowed)

	r.Get("/healthz", healthz(d.Version))
	r.Get("/readyz", readyz(d.Ready))
	mountDocs(r)

	r.Route("/api", func(r chi.Router) {
		r.Post("/auth/register", d.Auth.Register)
		r.Post("/auth/login", d.Auth.Login)
		r.Post("/payments/webhook", d.Payments.Webhook) // proves itself with a signature
		if d.Eval != nil {
			r.Post("/eval/actors", d.Eval.CreateActors)
		}

		// The only route that also takes its token from the query.
		r.With(d.Auth.Tokens().AuthenticateStream).Get("/orders/{id}/track", d.Track.Track)

		r.Group(func(r chi.Router) {
			r.Use(d.Auth.Tokens().Authenticate)
			d.Orders.Routes(r)
			d.Riders.Routes(r)
			d.Support.Routes(r)
			if d.MockPayments {
				r.Post("/payments/mock/pay", d.Payments.MockPay)
			}
		})
	})
	return r
}

func notFound(w http.ResponseWriter, r *http.Request) {
	respond.Error(r.Context(), w, respond.NewError(http.StatusNotFound, "NOT_FOUND", "There is nothing at this path"))
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	routes := chi.RouteContext(r.Context()).Routes
	for _, method := range []string{
		http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	} {
		if routes.Match(chi.NewRouteContext(), method, r.URL.Path) {
			w.Header().Add("Allow", method)
		}
	}
	respond.Error(r.Context(), w, respond.NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
		r.Method+" is not supported here"))
}
