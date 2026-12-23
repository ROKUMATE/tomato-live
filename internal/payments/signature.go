// Package payments verifies and applies payment webhooks, and plays the mock
// provider that sends them.
package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

const (
	signatureHeader = "X-Signature"
	maxClockSkew    = 5 * time.Minute
)

var (
	errSignature = respond.NewError(http.StatusUnauthorized, "INVALID_SIGNATURE", "X-Signature is missing or does not match the body")
	errTimestamp = respond.NewError(http.StatusUnauthorized, "SIGNATURE_EXPIRED", "The signature's timestamp is more than 5 minutes from now")
)

// mac returns HMAC-SHA256(secret, "<t>.<body>").
func mac(secret []byte, t string, body []byte) []byte {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(t))
	h.Write([]byte("."))
	h.Write(body)
	return h.Sum(nil)
}

// sign returns the X-Signature header for body.
func sign(secret []byte, now time.Time, body []byte) string {
	t := strconv.FormatInt(now.Unix(), 10)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac(secret, t, body))
}

// verify checks an X-Signature header: "t=<unix seconds>,v1=<hex>". There may be
// several v1, as there are while a secret is being changed; one match is enough.
func verify(secret []byte, header string, body []byte, now time.Time) error {
	var t string
	var candidates [][]byte
	for part := range strings.SplitSeq(header, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch name {
		case "t":
			t = value
		case "v1":
			if b, err := hex.DecodeString(value); err == nil {
				candidates = append(candidates, b)
			}
		}
	}
	seconds, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return errSignature
	}
	want, matched := mac(secret, t, body), false
	for _, c := range candidates {
		matched = matched || hmac.Equal(c, want)
	}
	if !matched {
		return errSignature
	}
	if sent := time.Unix(seconds, 0); sent.Before(now.Add(-maxClockSkew)) || sent.After(now.Add(maxClockSkew)) {
		return errTimestamp
	}
	return nil
}
