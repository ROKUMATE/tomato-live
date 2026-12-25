package evalhooks

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

type viewerResponse struct {
	Token     string    `json:"token"`
	TokenType string    `json:"token_type"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreateViewer handles POST /api/eval/viewer. A viewer has no account: the token is all
// there is, and its id only separates one viewer's rate limits from another's.
func (s *Service) CreateViewer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token, expires, err := s.tokens.Issue(auth.Principal{ID: uuid.New(), Role: auth.Viewer})
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusCreated, viewerResponse{Token: token, TokenType: "Bearer", ExpiresAt: expires})
}
