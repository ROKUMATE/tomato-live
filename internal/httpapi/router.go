// Package httpapi builds the router: middleware, health checks, docs and the
// routes of every module.
package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

// Deps is what the routes need.
type Deps struct {
	Auth *auth.Service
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

	r.Get("/healthz", healthz)
	r.Get("/readyz", readyz(d.Ready))
	mountDocs(r)

	r.Route("/api", func(r chi.Router) {
		r.Post("/auth/register", d.Auth.Register)
		r.Post("/auth/login", d.Auth.Login)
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
