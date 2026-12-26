package orders

import (
	"net/http"
	"strconv"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

// LeftoverAfter is the age at which ops stop looking at an open order. Orders of old
// test runs stay READY or PICKED_UP for ever. Dispatch doesn't know this limit: nothing
// is dropped.
const LeftoverAfter = 60 * time.Minute

// RecentOnly reads ?recent=, which leaves the leftovers out of a list.
func RecentOnly(r *http.Request) (bool, error) {
	s := r.URL.Query().Get("recent")
	if s == "" {
		return false, nil
	}
	recent, err := strconv.ParseBool(s)
	if err != nil {
		return false, respond.Fields{"recent": "must be true or false"}.Err()
	}
	return recent, nil
}
