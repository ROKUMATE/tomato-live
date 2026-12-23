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
