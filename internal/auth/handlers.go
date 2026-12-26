package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/menu"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/lenient"
	"github.com/ROKUMATE/tomato-live/internal/platform/money"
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
	maxMenuItems       = 100
)

type registerRequest struct {
	Role     Role   `json:"role"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	// Required for restaurants, optional for customers.
	Location *geo.Input `json:"location"`
	// Restaurants only.
	PrepMinutes *lenient.Int      `json:"prep_minutes"`
	Menu        []menuItemRequest `json:"menu"`
	// Riders only.
	Capacity *lenient.Int `json:"capacity"`

	// Set by normalize.
	point geo.Point
	menu  menu.Menu
}

type menuItemRequest struct {
	Name  string          `json:"name"`
	Price json.RawMessage `json:"price"`
}

// normalize cleans the input, fills in defaults and reports what is wrong.
func (in *registerRequest) normalize() error {
	in.Role = Role(strings.ToLower(strings.TrimSpace(string(in.Role))))
	if in.Role == Admin {
		return errAdminSignup
	}
	problems := respond.Fields{}
	if !in.Role.Valid() {
		problems["role"] = "must be customer, restaurant or rider"
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > maxNameRunes || strings.ContainsFunc(in.Name, unicode.IsControl) {
		problems["name"] = "must be 1 to 100 characters"
	}
	in.Email = normalizeEmail(in.Email)
	if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > maxEmailBytes {
		problems["email"] = "must be a valid email address"
	}
	if len(in.Password) < minPasswordBytes || len(in.Password) > maxPasswordBytes {
		problems["password"] = "must be 8 to 72 bytes long"
	}

	if in.Location != nil && in.Role != Rider {
		in.point = in.Location.Point("location", problems)
	}

	switch in.Role {
	case Restaurant:
		// Orders copy the pickup point from here, so dispatch can't work without it.
		if in.Location == nil {
			problems["location"] = "is required for restaurants: an object with lat and lng"
		}
		in.menu = parseMenu(in.Menu, problems)
		if in.PrepMinutes == nil {
			in.PrepMinutes = new(lenient.Int(defaultPrepMinutes))
		} else if *in.PrepMinutes < 0 || *in.PrepMinutes > maxPrepMinutes {
			problems["prep_minutes"] = "must be a whole number between 0 and 240"
		}
	case Rider:
		if in.Capacity == nil {
			in.Capacity = new(lenient.Int(defaultCapacity))
		} else if *in.Capacity < 1 || *in.Capacity > maxCapacity {
			problems["capacity"] = "must be a whole number between 1 and 10"
		}
	}
	return problems.Err()
}

func parseMenu(items []menuItemRequest, problems respond.Fields) menu.Menu {
	if len(items) > maxMenuItems {
		problems["menu"] = "must have at most 100 items"
		return nil
	}
	out := make(menu.Menu, len(items))
	for i, item := range items {
		field := fmt.Sprintf("menu[%d]", i)
		out[i].Name = strings.TrimSpace(item.Name)
		if n := utf8.RuneCountInString(out[i].Name); n == 0 || n > maxNameRunes || strings.ContainsFunc(out[i].Name, unicode.IsControl) {
			problems[field+".name"] = "must be 1 to 100 characters"
		}
		price, err := money.Parse(lenient.Text(item.Price))
		if err != nil || price <= 0 {
			problems[field+".price"] = "must be a number above 0 with at most 2 decimals"
		}
		out[i].Price = price
	}
	return out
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
