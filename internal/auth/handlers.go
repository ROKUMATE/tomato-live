package auth

import (
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const (
	maxNameRunes     = 100
	maxEmailBytes    = 254
	minPasswordBytes = 8
	maxPasswordBytes = 72 // bcrypt ignores anything longer

	defaultPrepMinutes = 15
	maxPrepMinutes     = 240
	defaultCapacity    = 2
	maxCapacity        = 10
)

type location struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

type registerRequest struct {
	Role     Role   `json:"role"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	// Restaurants only.
	Location    *location `json:"location"`
	PrepMinutes *int32    `json:"prep_minutes"`
	// Riders only.
	Capacity *int32 `json:"capacity"`
}

// normalize cleans the input, fills in defaults and reports what is wrong.
func (in *registerRequest) normalize() error {
	if in.Role == Admin {
		return errAdminSignup
	}
	problems := respond.Fields{}
	if !in.Role.Valid() {
		problems["role"] = "must be customer, restaurant or rider"
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > maxNameRunes {
		problems["name"] = "must be 1 to 100 characters"
	}
	in.Email = normalizeEmail(in.Email)
	if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > maxEmailBytes {
		problems["email"] = "must be a valid email address"
	}
	if len(in.Password) < minPasswordBytes || len(in.Password) > maxPasswordBytes {
		problems["password"] = "must be 8 to 72 bytes long"
	}

	switch in.Role {
	case Restaurant:
		// Orders copy the pickup point from here, so dispatch can't work without it.
		if in.Location == nil || in.Location.Lat == nil || in.Location.Lng == nil {
			problems["location"] = "restaurants must send lat and lng"
		} else {
			if *in.Location.Lat < -90 || *in.Location.Lat > 90 {
				problems["location.lat"] = "must be between -90 and 90"
			}
			if *in.Location.Lng < -180 || *in.Location.Lng > 180 {
				problems["location.lng"] = "must be between -180 and 180"
			}
		}
		if in.PrepMinutes == nil {
			in.PrepMinutes = new(int32(defaultPrepMinutes))
		} else if *in.PrepMinutes < 0 || *in.PrepMinutes > maxPrepMinutes {
			problems["prep_minutes"] = "must be between 0 and 240"
		}
	case Rider:
		if in.Capacity == nil {
			in.Capacity = new(int32(defaultCapacity))
		} else if *in.Capacity < 1 || *in.Capacity > maxCapacity {
			problems["capacity"] = "must be between 1 and 10"
		}
	}
	return problems.Err()
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type sessionResponse struct {
	Token     string       `json:"token"`
	TokenType string       `json:"token_type"`
	ExpiresAt time.Time    `json:"expires_at"`
	User      userResponse `json:"user"`
}

type userResponse struct {
	ID    uuid.UUID `json:"id"`
	Role  Role      `json:"role"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

// Register handles POST /api/auth/register.
func (s *Service) Register(w http.ResponseWriter, r *http.Request) {
	var in registerRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	if err := in.normalize(); err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	user, err := s.register(r.Context(), in)
	if err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	s.writeSession(w, r, http.StatusCreated, user)
}

// Login handles POST /api/auth/login.
func (s *Service) Login(w http.ResponseWriter, r *http.Request) {
	var in loginRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	in.Email = normalizeEmail(in.Email)
	problems := respond.Fields{}
	if in.Email == "" {
		problems["email"] = "is required"
	}
	if in.Password == "" {
		problems["password"] = "is required"
	}
	if err := problems.Err(); err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	user, err := s.login(r.Context(), in.Email, in.Password)
	if err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	s.writeSession(w, r, http.StatusOK, user)
}

func (s *Service) writeSession(w http.ResponseWriter, r *http.Request, status int, user dbgen.User) {
	role := Role(user.Role)
	token, expires, err := s.tokens.Issue(Principal{ID: user.ID, Role: role})
	if err != nil {
		respond.Error(r.Context(), w, err)
		return
	}
	out := userResponse{ID: user.ID, Role: role, Name: user.Name}
	if user.Email != nil {
		out.Email = *user.Email
	}
	respond.JSON(r.Context(), w, status, sessionResponse{
		Token: token, TokenType: "Bearer", ExpiresAt: expires, User: out,
	})
}
