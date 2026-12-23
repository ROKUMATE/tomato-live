// Package config reads settings from the environment and refuses to start on a
// bad one. Every problem is reported at once, and secret values are never printed.
package config

import (
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	minJWTSecretBytes     = 32
	minAdminPasswordBytes = 12
	maxPasswordBytes      = 72 // bcrypt ignores anything longer
)

// Config is everything `tomato serve` needs.
type Config struct {
	HTTPAddr        string
	DatabaseURL     string
	DBMaxConns      int32
	RedisURL        string
	JWTSecret       string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
	// AdminEmail and AdminPassword create the admin account at startup. Both are
	// empty when no admin is wanted. There is no other way to make an admin.
	AdminEmail    string
	AdminPassword string
	// WebhookSecret signs payment webhooks.
	WebhookSecret string
	// AutoAcceptOnPayment moves a paid order to ACCEPTED without waiting for the
	// restaurant.
	AutoAcceptOnPayment bool
	// MockPayments opens /api/payments/mock/pay, where customers can pay for
	// their orders without money. Never turn it on in production.
	MockPayments bool
	// EvalMode opens /api/eval/actors to anyone and trusts prices sent by
	// clients. Never turn it on in production.
	EvalMode bool
}

// Load reads the settings for `tomato serve`. Pass os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	c := Config{
		HTTPAddr:        r.optional("HTTP_ADDR", ":8080"),
		DatabaseURL:     r.databaseURL(),
		DBMaxConns:      r.dbMaxConns(),
		RedisURL:        r.url("REDIS_URL", "redis://localhost:6379/0", "redis", "rediss"),
		JWTSecret:       r.jwtSecret(),
		LogLevel:        r.logLevel(),
		ShutdownTimeout: r.duration("SHUTDOWN_TIMEOUT", 15*time.Second),

		WebhookSecret:       r.webhookSecret(),
		AutoAcceptOnPayment: r.boolean("AUTO_ACCEPT_ON_PAYMENT", true),
		MockPayments:        r.boolean("MOCK_PAYMENTS", false),
		EvalMode:            r.boolean("EVAL_MODE", false),
	}
	c.AdminEmail, c.AdminPassword = r.admin()
	return c, r.err()
}

// LoadDatabaseURL reads the one setting `tomato migrate` needs.
func LoadDatabaseURL(getenv func(string) string) (string, error) {
	r := reader{getenv: getenv}
	u := r.databaseURL()
	return u, r.err()
}

type reader struct {
	getenv   func(string) string
	problems []string
}

func (r *reader) err() error {
	if len(r.problems) == 0 {
		return nil
	}
	return fmt.Errorf("invalid configuration (see .env.example):\n  - %s", strings.Join(r.problems, "\n  - "))
}

func (r *reader) problem(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

func (r *reader) get(name string) string { return strings.TrimSpace(r.getenv(name)) }

func (r *reader) optional(name, fallback string) string {
	if v := r.get(name); v != "" {
		return v
	}
	return fallback
}

func (r *reader) databaseURL() string {
	return r.url("DATABASE_URL", "postgres://user:password@localhost:5432/tomato", "postgres", "postgresql")
}

func (r *reader) url(name, example string, schemes ...string) string {
	v := r.get(name)
	if v == "" {
		r.problem("%s is required, for example %s", name, example)
		return ""
	}
	// The parse error would quote the URL, password included, so it is dropped.
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || !slices.Contains(schemes, u.Scheme) {
		r.problem("%s must be a URL like %s", name, example)
		return ""
	}
	return v
}

func (r *reader) jwtSecret() string {
	v := r.get("JWT_SECRET")
	switch {
	case v == "":
		r.problem("JWT_SECRET is required; create one with: openssl rand -hex 32")
	case len(v) < minJWTSecretBytes:
		r.problem("JWT_SECRET must be at least %d characters, got %d", minJWTSecretBytes, len(v))
	}
	return v
}

func (r *reader) webhookSecret() string {
	v := r.get("WEBHOOK_SECRET")
	if v == "" {
		r.problem("WEBHOOK_SECRET is required; it signs payment webhooks")
	}
	return v
}

func (r *reader) dbMaxConns() int32 {
	n, err := strconv.ParseInt(r.optional("DB_MAX_CONNS", "30"), 10, 32)
	if err != nil || n < 1 || n > 1000 {
		r.problem("DB_MAX_CONNS must be a whole number from 1 to 1000")
		return 0
	}
	return int32(n)
}

func (r *reader) boolean(name string, fallback bool) bool {
	v := r.get(name)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.problem("%s must be true or false", name)
	}
	return b
}

func (r *reader) logLevel() slog.Level {
	var level slog.Level
	if err := level.UnmarshalText([]byte(r.optional("LOG_LEVEL", "info"))); err != nil {
		r.problem("LOG_LEVEL must be debug, info, warn or error")
	}
	return level
}

func (r *reader) duration(name string, fallback time.Duration) time.Duration {
	v := r.get(name)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.problem("%s must be a positive duration such as 15s", name)
	}
	return d
}

func (r *reader) admin() (email, password string) {
	email, password = strings.ToLower(r.get("ADMIN_EMAIL")), r.getenv("ADMIN_PASSWORD")
	if email == "" && password == "" {
		return "", ""
	}
	if email == "" || password == "" {
		r.problem("ADMIN_EMAIL and ADMIN_PASSWORD must be set together, or both left empty")
		return "", ""
	}
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		r.problem("ADMIN_EMAIL must be an email address")
	}
	if len(password) < minAdminPasswordBytes || len(password) > maxPasswordBytes {
		r.problem("ADMIN_PASSWORD must be %d to %d bytes long", minAdminPasswordBytes, maxPasswordBytes)
	}
	return email, password
}
