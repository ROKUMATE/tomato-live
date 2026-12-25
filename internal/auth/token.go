// Package auth handles accounts, JWTs, roles and resource ownership.
package auth

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
)

// TokenTTL is how long a token stays valid.
const TokenTTL = 24 * time.Hour

const issuer = "tomato-live"

// Role is what a user may do.
type Role string

// The four roles.
const (
	Customer   Role = "customer"
	Restaurant Role = "restaurant"
	Rider      Role = "rider"
	Admin      Role = "admin"
)

// Viewer may look at ops and at the orders of test accounts, and at nothing else: see
// ConfineViewer. It has no account, so it is not one of the four. Only
// /api/eval/viewer gives a token for it.
const Viewer Role = "viewer"

// Valid reports whether r is one of the four roles.
func (r Role) Valid() bool {
	switch r {
	case Customer, Restaurant, Rider, Admin:
		return true
	}
	return false
}

// Principal is the caller, as proved by their token.
type Principal struct {
	ID   uuid.UUID
	Role Role
}

// Tokens issues and checks JWTs signed with one secret.
type Tokens struct {
	secret []byte
	now    clock.Clock
}

// NewTokens returns a Tokens that signs with secret.
func NewTokens(secret string, now clock.Clock) *Tokens {
	return &Tokens{secret: []byte(secret), now: now}
}

type claims struct {
	Role Role `json:"role"`
	jwt.RegisteredClaims
}

// Issue returns a signed token for p and the time it expires.
func (t *Tokens) Issue(p Principal) (string, time.Time, error) {
	now := t.now()
	expires := now.Add(TokenTTL).Truncate(time.Second)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Role: p.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   p.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}).SignedString(t.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign token: %w", err)
	}
	return token, expires, nil
}

var (
	errNoToken      = respond.NewError(http.StatusUnauthorized, "UNAUTHORIZED", "Send a token in the header: Authorization: Bearer <token>")
	errInvalidToken = respond.NewError(http.StatusUnauthorized, "INVALID_TOKEN", "Token is not valid")
	errExpiredToken = respond.NewError(http.StatusUnauthorized, "TOKEN_EXPIRED", "Token has expired, log in again")
)

// Verify checks the signature, issuer and expiry of a token.
func (t *Tokens) Verify(raw string) (Principal, error) {
	var c claims
	_, err := jwt.ParseWithClaims(raw, &c,
		func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(t.now),
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return Principal{}, errExpiredToken
	}
	if err != nil {
		return Principal{}, errInvalidToken
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil || !c.Role.Valid() && c.Role != Viewer {
		return Principal{}, errInvalidToken
	}
	return Principal{ID: id, Role: c.Role}, nil
}
