// Package httpapi builds the router: middleware, health checks, docs and the
// routes of every module.
package httpapi

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/evalhooks"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/payments"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/support"
	"github.com/ROKUMATE/tomato-live/internal/surge"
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
	// Surge is nil without SURGE. Its route then says so.
	Surge *surge.Meter
	// Limits is nil without RATE_LIMIT.
	Limits *ratelimit.Limiter
	// Pages is the built frontend. Without a build it is nil, and there are no pages.
	Pages fs.FS
	// Ready lists the dependencies /readyz checks.
	Ready []Dependency
}

// NewRouter returns the whole API and the pages. Every route added here must also be in
// openapi.yaml, or TestEveryRouteIsDocumented fails.
func NewRouter(d Deps) *chi.Mux {
	r := chi.NewRouter()
	r.Use(requestID, accessLog, recoverPanic, trimSlash)
	r.NotFound(notFound)
	r.MethodNotAllowed(methodNotAllowed)

	r.Get("/healthz", healthz(d.Version))
	r.Get("/readyz", readyz(d.Ready))
	mountDocs(r)
	if d.Pages != nil {
		if err := mountPages(r, d.Pages); err != nil {
			panic(err) // unreachable: web.Files has seen the index
		}
	}

	r.Route("/api", func(r chi.Router) {
		logins := r.With(d.Limits.ByIP(ratelimit.Logins))
		logins.Post("/auth/register", d.Auth.Register)
		logins.Post("/auth/login", d.Auth.Login)
		// It proves itself with a signature, so it needs no limit either.
		r.Post("/payments/webhook", d.Payments.Webhook)
		if d.Eval != nil {
			r.With(d.Limits.ByIP(ratelimit.EvalActors)).Post("/eval/actors", d.Eval.CreateActors)
			r.With(d.Limits.ByIP(ratelimit.EvalViewers)).Post("/eval/viewer", d.Eval.CreateViewer)
		}

		confineViewer := auth.ConfineViewer(d.Eval != nil, viewerMay)

		// The only route that also takes its token from the query.
		r.With(d.Auth.Tokens().AuthenticateStream, confineViewer, d.Limits.ByAccount(limitOf), d.Limits.Streams).
			Get("/orders/{id}/track", d.Track.Track)

		r.Group(func(r chi.Router) {
			r.Use(d.Auth.Tokens().Authenticate, confineViewer, d.Limits.ByAccount(limitOf))
			d.Orders.Routes(r)
			d.Riders.Routes(r)
			d.Support.Routes(r)
			r.With(auth.RequireRole(auth.Admin, auth.Viewer)).Get("/ops/surge", d.Surge.Handle)
			if d.MockPayments {
				r.Post("/payments/mock/pay", d.Payments.MockPay)
			}
		})
	})
	return r
}

// viewerMay is all that a viewer can do.
func viewerMay(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/api/orders" || strings.HasPrefix(r.URL.Path, "/api/ops/"))
}

// limitOf returns the bucket for a request with a token. Everything but reading,
// ordering and pinging shares one.
func limitOf(r *http.Request) (g ratelimit.Group, limited bool) {
	switch path := r.URL.Path; {
	case path == "/api/support/ask":
		return g, false // it has a limit of its own
	case r.Method == http.MethodGet:
		return ratelimit.Reads, true
	case path == "/api/orders":
		return ratelimit.CreateOrders, true
	case strings.HasPrefix(path, "/api/riders/") && strings.HasSuffix(path, "/location"):
		return ratelimit.Pings, true
	default:
		return ratelimit.Writes, true
	}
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
