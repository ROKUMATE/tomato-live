package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

var (
	errEmailTaken         = respond.NewError(http.StatusConflict, "EMAIL_TAKEN", "An account with this email already exists")
	errInvalidCredentials = respond.NewError(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email or password is wrong")
	errAdminSignup        = respond.NewError(http.StatusForbidden, "ADMIN_SIGNUP_FORBIDDEN", "Admin accounts cannot be created through signup")
)

// Service creates accounts and checks passwords.
type Service struct {
	pool   *pgxpool.Pool
	tokens *Tokens
}

// NewService returns a Service that issues tokens with tokens.
func NewService(pool *pgxpool.Pool, tokens *Tokens) *Service {
	return &Service{pool: pool, tokens: tokens}
}

// decoyHash is compared when there is no real hash, so that a login for an
// unknown email takes as long as one with a wrong password. Nobody knows the
// password behind it.
var decoyHash = sync.OnceValues(func() ([]byte, error) {
	return bcrypt.GenerateFromPassword([]byte(uuid.NewString()), bcrypt.DefaultCost)
})

// Tokens returns the token issuer, whose Authenticate guards protected routes.
func (s *Service) Tokens() *Tokens { return s.tokens }

func (s *Service) register(ctx context.Context, in registerRequest) (dbgen.User, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return dbgen.User{}, fmt.Errorf("hash password: %w", err)
	}
	passwordHash := string(hash)

	var user dbgen.User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		var err error
		user, err = q.CreateUser(ctx, dbgen.CreateUserParams{
			Role: string(in.Role), Name: in.Name, Email: &in.Email, PasswordHash: &passwordHash,
		})
		if err != nil {
			return err
		}
		switch in.Role {
		case Customer:
			if in.Location == nil {
				return nil
			}
			return q.CreateCustomer(ctx, dbgen.CreateCustomerParams{ID: user.ID, Lat: in.point.Lat, Lng: in.point.Lng})
		case Restaurant:
			items, err := in.menu.Encode()
			if err != nil {
				return fmt.Errorf("encode menu: %w", err)
			}
			return q.CreateRestaurant(ctx, dbgen.CreateRestaurantParams{
				ID: user.ID, Lat: in.point.Lat, Lng: in.point.Lng, PrepMinutes: int32(*in.PrepMinutes), Menu: items, //nolint:gosec // normalize checked the range
			})
		case Rider:
			return q.CreateRider(ctx, dbgen.CreateRiderParams{ID: user.ID, Capacity: int32(*in.Capacity)}) //nolint:gosec // as above
		}
		return nil
	})
	if pg.IsUniqueViolation(err, "users_email_key") {
		return dbgen.User{}, errEmailTaken
	}
	if err != nil {
		return dbgen.User{}, fmt.Errorf("create %s account: %w", in.Role, err)
	}
	return user, nil
}

func (s *Service) login(ctx context.Context, email, password string) (dbgen.User, error) {
	user, err := dbgen.New(s.pool).GetUserByEmail(ctx, &email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return dbgen.User{}, fmt.Errorf("load user: %w", err)
	}
	hash, err := decoyHash()
	if err != nil {
		return dbgen.User{}, fmt.Errorf("create decoy hash: %w", err)
	}
	if user.PasswordHash != nil {
		hash = []byte(*user.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return dbgen.User{}, errInvalidCredentials
	}
	return user, nil
}

// EnsureAdmin creates the admin account, or updates its password. It fails when
// the email already belongs to someone who is not an admin.
func (s *Service) EnsureAdmin(ctx context.Context, email, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}
	passwordHash := string(hash)
	_, err = dbgen.New(s.pool).UpsertAdmin(ctx, dbgen.UpsertAdminParams{
		Name: "Admin", Email: &email, PasswordHash: &passwordHash,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("ADMIN_EMAIL already belongs to an account that is not an admin; use another email")
	}
	if err != nil {
		return fmt.Errorf("create admin: %w", err)
	}
	return nil
}
