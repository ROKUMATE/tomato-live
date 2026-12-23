// Package page reads and writes the limit and cursor of list endpoints. Lists
// run from newest to oldest, and a cursor names the last row already sent.
package page

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

const (
	defaultLimit = 20
	maxLimit     = 100
)

// Request is which rows the client wants. Before and BeforeID are nil on the
// first page.
type Request struct {
	Limit    int
	Before   *time.Time
	BeforeID *uuid.UUID
}

// Parse reads ?limit= and ?cursor=.
func Parse(r *http.Request) (Request, error) {
	out := Request{Limit: defaultLimit}
	problems := respond.Fields{}
	query := r.URL.Query()
	if s := query.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxLimit {
			problems["limit"] = fmt.Sprintf("must be between 1 and %d", maxLimit)
		}
		out.Limit = n
	}
	if s := query.Get("cursor"); s != "" {
		at, id, err := decode(s)
		if err != nil {
			problems["cursor"] = "must be the next_cursor of an earlier response"
		}
		out.Before, out.BeforeID = &at, &id
	}
	return out, problems.Err()
}

// MaxRows is how many rows to query: one more than the page, to learn whether
// another page follows.
func (r Request) MaxRows() int32 { return int32(r.Limit) + 1 } //nolint:gosec // Limit is at most 100

// Cut trims rows to one page and returns the cursor of the next, or nil on the
// last page. key returns the sort key of a row.
func Cut[T any](r Request, rows []T, key func(T) (time.Time, uuid.UUID)) ([]T, *string) {
	if len(rows) <= r.Limit {
		return rows, nil
	}
	rows = rows[:r.Limit]
	at, id := key(rows[len(rows)-1])
	cursor := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d.%s", at.UnixMicro(), id))
	return rows, &cursor
}

func decode(cursor string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	micros, rawID, _ := strings.Cut(string(raw), ".")
	at, err := strconv.ParseInt(micros, 10, 64)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	// Postgres timestamps end in the year 294276; anything later is not ours.
	if at < 0 || at > 1<<52 {
		return time.Time{}, uuid.Nil, fmt.Errorf("timestamp out of range")
	}
	id, err := uuid.Parse(rawID)
	return time.UnixMicro(at), id, err
}
