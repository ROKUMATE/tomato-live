package auth

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

type principalKey struct{}

// streamTokenParams are the names of the token in a query. The first is documented, the
// second is what people try.
var streamTokenParams = []string{"access_token", "token"}

// PrincipalFrom returns the caller. It is only set behind Authenticate.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Authenticate lets a request through only with a valid bearer token.
func (t *Tokens) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || raw == "" {
			unauthorized(w, r, errNoToken)
			return
		}
		p, err := t.Verify(strings.TrimSpace(raw))
		if err != nil {
			unauthorized(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

// AuthenticateStream is Authenticate for the tracking stream alone. A browser's
// EventSource can't set headers, so without an Authorization header the token may
// also come as ?access_token= or ?token=. It is taken out of the URL, so that
// nothing behind this can log it.
func (t *Tokens) AuthenticateStream(next http.Handler) http.Handler {
	next = t.Authenticate(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range streamTokenParams {
			query := r.URL.Query()
			if !query.Has(name) {
				continue
			}
			raw := query.Get(name)
			query.Del(name)
			r = r.Clone(r.Context())
			r.URL.RawQuery = query.Encode()
			r.RequestURI = r.URL.RequestURI()
			if r.Header.Get("Authorization") == "" && raw != "" {
				r.Header.Set("Authorization", "Bearer "+raw)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorized(w http.ResponseWriter, r *http.Request, err error) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	respond.Error(r.Context(), w, err)
}

// RequireRole lets a request through only for the listed roles. Admin is not
// implied. Use it after Authenticate.
func RequireRole(roles ...Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				unauthorized(w, r, errNoToken)
				return
			}
			if !slices.Contains(roles, p.Role) {
				respond.Error(r.Context(), w, respond.NewError(http.StatusForbidden, "FORBIDDEN",
					"Your role ("+string(p.Role)+") cannot do this"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ConfineViewer keeps viewers to the requests that may allows, so that a route nobody
// thought of is closed to them. Without EVAL_MODE there are no viewers, and a token from
// before it was turned off is worth nothing. Use it after Authenticate.
func ConfineViewer(evalMode bool, may func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p, _ := PrincipalFrom(r.Context()); p.Role == Viewer {
				if !evalMode {
					unauthorized(w, r, errInvalidToken)
					return
				}
				if !may(r) {
					respond.Error(r.Context(), w, respond.NewError(http.StatusForbidden, "FORBIDDEN",
						"Your role ("+string(p.Role)+") can only read GET /api/orders and GET /api/ops/..."))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ErrNotYours is the 403 for someone else's resource.
var ErrNotYours = respond.NewError(http.StatusForbidden, "NOT_YOURS", "This belongs to someone else")

// RequireOwner returns nil when the caller is one of owners or an admin, and a
// 403 otherwise. Use it once the resource is loaded, for example with an
// order's customer, restaurant and rider ids.
func RequireOwner(ctx context.Context, owners ...uuid.UUID) error {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return errNoToken
	}
	if p.Role == Admin || slices.Contains(owners, p.ID) {
		return nil
	}
	return ErrNotYours
}

// RequireSelf is RequireOwner for routes whose path parameter is the owner's
// id, such as /api/riders/{id}/location.
func RequireSelf(param string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.Parse(chi.URLParam(r, param))
			if err != nil {
				respond.Error(r.Context(), w, respond.Fields{param: "must be a UUID"}.Err())
				return
			}
			if err := RequireOwner(r.Context(), id); err != nil {
				respond.Error(r.Context(), w, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
