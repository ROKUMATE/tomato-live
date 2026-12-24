package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

const readyTimeout = 2 * time.Second

// Dependency is something the server can't work without.
type Dependency struct {
	Name string
	Ping func(context.Context) error
}

// healthz says the process is up. It checks nothing else, so that a database
// outage doesn't get the process restarted. A deployment finds out from the version
// whether the new code is running.
func healthz(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok", "version": version})
	}
}

// readyz says whether every dependency answers.
func readyz(deps []Dependency) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()

		errs := make([]error, len(deps))
		var wg sync.WaitGroup
		for i, dep := range deps {
			wg.Go(func() { errs[i] = dep.Ping(ctx) })
		}
		wg.Wait()
		if err := errors.Join(errs...); respond.HungUp(r.Context(), err) {
			respond.Error(r.Context(), w, err)
			return
		}

		checks := make(map[string]any, len(deps))
		ready := true
		for i, dep := range deps {
			checks[dep.Name] = "ok"
			if errs[i] != nil {
				ready = false
				checks[dep.Name] = "down"
				slog.WarnContext(r.Context(), "dependency is down", "dependency", dep.Name, "error", errs[i])
			}
		}
		if !ready {
			respond.Error(r.Context(), w, &respond.APIError{
				Status:  http.StatusServiceUnavailable,
				Code:    "NOT_READY",
				Message: "A dependency is not answering",
				Details: checks,
			})
			return
		}
		respond.JSON(r.Context(), w, http.StatusOK, map[string]any{"status": "ok", "checks": checks})
	}
}
