package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
)

var testSecret = strings.Repeat("s", 32)

func TestTokenLasts24Hours(t *testing.T) {
	issued := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := issued
	tokens := NewTokens(testSecret, func() time.Time { return now })
	want := Principal{ID: uuid.New(), Role: Rider}

	raw, expires, err := tokens.Issue(want)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(issued.Add(24 * time.Hour)) {
		t.Errorf("expires at %v, want 24h after %v", expires, issued)
	}

	now = issued.Add(24*time.Hour - time.Second)
	if got, err := tokens.Verify(raw); err != nil || got != want {
		t.Errorf("a second before expiry: got %+v, %v", got, err)
	}
	now = issued.Add(24 * time.Hour)
	if _, err := tokens.Verify(raw); !errors.Is(err, errExpiredToken) {
		t.Errorf("at expiry: got %v, want TOKEN_EXPIRED", err)
	}
}

func TestVerifyRejectsForgedTokens(t *testing.T) {
	tokens := NewTokens(testSecret, clock.System)
	valid := func() claims {
		return claims{Role: Customer, RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		}}
	}
	sign := func(method jwt.SigningMethod, key any, change func(*claims)) string {
		c := valid()
		if change != nil {
			change(&c)
		}
		raw, err := jwt.NewWithClaims(method, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	secret := []byte(testSecret)

	if _, err := tokens.Verify(sign(jwt.SigningMethodHS256, secret, nil)); err != nil {
		t.Fatalf("the control token was rejected: %v", err)
	}
	for name, raw := range map[string]string{
		"garbage":          "not-a-token",
		"another secret":   sign(jwt.SigningMethodHS256, []byte(strings.Repeat("x", 32)), nil),
		"alg none":         sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, nil),
		"another alg":      sign(jwt.SigningMethodHS512, secret, nil),
		"another issuer":   sign(jwt.SigningMethodHS256, secret, func(c *claims) { c.Issuer = "other" }),
		"no expiry":        sign(jwt.SigningMethodHS256, secret, func(c *claims) { c.ExpiresAt = nil }),
		"unknown role":     sign(jwt.SigningMethodHS256, secret, func(c *claims) { c.Role = "root" }),
		"subject not uuid": sign(jwt.SigningMethodHS256, secret, func(c *claims) { c.Subject = "1" }),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := tokens.Verify(raw); !errors.Is(err, errInvalidToken) {
				t.Errorf("got %v, want INVALID_TOKEN", err)
			}
		})
	}
}
