// Package respond writes every JSON response, including the one error envelope
// the API uses, and decodes request bodies.
package respond

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/ROKUMATE/tomato-live/internal/platform/reqid"
)

// MaxBodyBytes is the limit for an ordinary JSON body.
const MaxBodyBytes = 1 << 20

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

// StatusHungUp is what the logs call a request whose client went away before the
// answer. nginx made the number up. It is never sent, because nobody is there.
const StatusHungUp = 499

// HungUp reports whether err comes from the client going away. Both have to be
// cancelled: the error alone would also be a fault of ours that cancelled something,
// and the context alone would hide a real failure that a hang-up happened to follow.
func HungUp(ctx context.Context, err error) bool {
	return errors.Is(ctx.Err(), context.Canceled) && errors.Is(err, context.Canceled)
}

// Error writes err in the envelope. When the client has hung up it writes nothing.
func Error(ctx context.Context, w http.ResponseWriter, err error) {
	if HungUp(ctx, err) {
		slog.InfoContext(ctx, "the client hung up", "status", StatusHungUp, "error", err)
		return
	}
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
	body, err := ReadBody(w, r, MaxBodyBytes)
	if err != nil {
		return err
	}
	return Unmarshal(body, dst)
}

// ReadBody returns the raw request body, or a 413 when it is over limit bytes.
func ReadBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, NewError(http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE",
			fmt.Sprintf("Request body is larger than %d KB", limit>>10))
	}
	if err != nil {
		return nil, malformed("Request body could not be read")
	}
	return body, nil
}

// Unmarshal is Decode for a body that has already been read.
func Unmarshal(body []byte, dst any) error {
	if len(bytes.TrimSpace(body)) == 0 {
		return malformed("Request body is empty")
	}
	err := json.Unmarshal(body, dst)
	var wrongType *json.UnmarshalTypeError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return Fields{wrongType.Field: "has the wrong type: got " + wrongType.Value}.Err()
	default:
		return malformed("Request body is not a valid JSON object")
	}
}

func malformed(message string) error {
	return NewError(http.StatusBadRequest, "MALFORMED_JSON", message)
}
