// Package respond writes every JSON response, including the one error envelope
// the API uses, and decodes request bodies.
package respond

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/ROKUMATE/tomato-live/internal/platform/reqid"
)

const maxBodyBytes = 1 << 20

// APIError is an error the client is meant to see. Any other error becomes a
// 500 whose cause is logged and never sent.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// NewError returns an APIError without details.
func NewError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

// Fields maps a request field to what is wrong with it.
type Fields map[string]string

// Err returns nil when there are no problems, and otherwise a 400 that lists them.
func (f Fields) Err() error {
	if len(f) == 0 {
		return nil
	}
	return &APIError{
		Status:  http.StatusBadRequest,
		Code:    "VALIDATION_FAILED",
		Message: "Some fields are missing or invalid",
		Details: map[string]any{"fields": f},
	}
}

type envelope struct {
	Error envelopeBody `json:"error"`
}

type envelopeBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"request_id"`
}

// JSON writes v with the given status.
func JSON(ctx context.Context, w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		Error(ctx, w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.DebugContext(ctx, "client went away before the response was written", "error", err)
	}
}

// Error writes err in the envelope.
func Error(ctx context.Context, w http.ResponseWriter, err error) {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		slog.ErrorContext(ctx, "request failed", "error", err)
		apiErr = NewError(http.StatusInternalServerError, "INTERNAL", "Something went wrong on our side")
	}
	details := apiErr.Details
	if details == nil {
		details = map[string]any{}
	}
	JSON(ctx, w, apiErr.Status, envelope{envelopeBody{
		Code:      apiErr.Code,
		Message:   apiErr.Message,
		Details:   details,
		RequestID: reqid.From(ctx),
	}})
}

// Decode reads one JSON object from the request body into dst. Unknown fields
// are ignored. The error is ready to pass to Error.
func Decode(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	err := dec.Decode(dst)
	if err == nil {
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return malformed("Request body must hold a single JSON object")
		}
		return nil
	}

	var tooLarge *http.MaxBytesError
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		return NewError(http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body is larger than 1 MB")
	case errors.Is(err, io.EOF):
		return malformed("Request body is empty")
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return Fields{wrongType.Field: "has the wrong type: got " + wrongType.Value}.Err()
	default:
		return malformed("Request body is not a valid JSON object")
	}
}

func malformed(message string) error {
	return NewError(http.StatusBadRequest, "MALFORMED_JSON", message)
}
