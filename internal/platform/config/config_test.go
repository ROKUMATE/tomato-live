package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(overrides map[string]string) func(string) string {
	vars := map[string]string{
		"DATABASE_URL":   "postgres://u:p@localhost:5432/tomato",
		"REDIS_URL":      "redis://localhost:6379/0",
		"JWT_SECRET":     strings.Repeat("k", 32),
		"WEBHOOK_SECRET": "whsec_test",
	}
	for k, v := range overrides {
		vars[k] = v
	}
	return func(name string) string { return vars[name] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.LogLevel != slog.LevelInfo || c.ShutdownTimeout != 15*time.Second {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if c.DBMaxConns != 30 || c.MaxStreams != 5000 || c.EvalMode || c.MockPayments || !c.AutoAcceptOnPayment {
		t.Errorf("unexpected defaults: %+v", c)
	}
}

func TestLoadDispatchSettings(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	// The brief's 30 and 60 seconds, and ARCHITECTURE sections 6 and 7.
	if c.OfferTTL != 30*time.Second || c.OfflineAfter != 60*time.Second || c.DispatchWorkers != 8 ||
		c.DispatchRadius != 5000 || c.DispatchMaxRadius != 8000 {
		t.Errorf("unexpected defaults: %+v", c)
	}
	c, err = Load(env(map[string]string{"DISPATCH_WORKERS": "0", "OFFER_TTL": "600ms"}))
	if err != nil || c.DispatchWorkers != 0 || c.OfferTTL != 600*time.Millisecond {
		t.Errorf("got %d workers and %v, %v", c.DispatchWorkers, c.OfferTTL, err)
	}
}

func TestLoadBonusFeatures(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || !c.RateLimit || !c.Batching || !c.Surge || c.DispatchSurgeRadius != 12_000 || c.TrustedProxy {
		t.Errorf("unexpected defaults: %+v, %v", c, err)
	}
	c, err = Load(env(map[string]string{"RATE_LIMIT": "false", "BATCHING": "false", "SURGE": "false", "TRUSTED_PROXY": "true"}))
	if err != nil || c.RateLimit || c.Batching || c.Surge || !c.TrustedProxy {
		t.Errorf("not turned around: %+v, %v", c, err)
	}
}

func TestSurgeRadiusFollowsTheMaximum(t *testing.T) {
	c, err := Load(env(map[string]string{"DISPATCH_MAX_RADIUS_M": "15000"}))
	if err != nil || c.DispatchSurgeRadius != 15_000 {
		t.Errorf("got %v, %v", c.DispatchSurgeRadius, err)
	}
}

func TestLoadSupportSettings(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || c.AnthropicAPIKey != "" || c.LLMModel != "claude-haiku-5-5" || c.LLMDailyLimit != 500 {
		t.Errorf("got model %q, limit %d, %v", c.LLMModel, c.LLMDailyLimit, err)
	}
	c, err = Load(env(map[string]string{"ANTHROPIC_API_KEY": " key ", "LLM_MODEL": "other", "LLM_DAILY_LIMIT": "0"}))
	if err != nil || c.AnthropicAPIKey != "key" || c.LLMModel != "other" || c.LLMDailyLimit != 0 {
		t.Errorf("got model %q, limit %d, %v", c.LLMModel, c.LLMDailyLimit, err)
	}
}

func TestLoadReportsEveryMissingSettingAtOnce(t *testing.T) {
	_, err := Load(func(string) string { return "" })
	if err == nil {
		t.Fatal("an empty environment was accepted")
	}
	for _, name := range []string{"DATABASE_URL is required", "REDIS_URL is required", "JWT_SECRET is required", "WEBHOOK_SECRET is required"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("message does not say %q:\n%v", name, err)
		}
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"short jwt secret", map[string]string{"JWT_SECRET": "short"}, "JWT_SECRET must be at least 32"},
		{"wrong database scheme", map[string]string{"DATABASE_URL": "mysql://u:p@h/db"}, "DATABASE_URL must be a URL"},
		{"redis without scheme", map[string]string{"REDIS_URL": "localhost:6379"}, "REDIS_URL must be a URL"},
		{"log level", map[string]string{"LOG_LEVEL": "loud"}, "LOG_LEVEL must be"},
		{"pool size", map[string]string{"DB_MAX_CONNS": "0"}, "DB_MAX_CONNS must be"},
		{"no streams", map[string]string{"MAX_STREAMS": "0"}, "MAX_STREAMS must be"},
		{"streams", map[string]string{"MAX_STREAMS": "many"}, "MAX_STREAMS must be"},
		{"eval mode", map[string]string{"EVAL_MODE": "maybe"}, "EVAL_MODE must be"},
		{"mock payments", map[string]string{"MOCK_PAYMENTS": "maybe"}, "MOCK_PAYMENTS must be"},
		{"rate limit", map[string]string{"RATE_LIMIT": "maybe"}, "RATE_LIMIT must be"},
		{"trusted proxy", map[string]string{"TRUSTED_PROXY": "maybe"}, "TRUSTED_PROXY must be"},
		{"negative workers", map[string]string{"DISPATCH_WORKERS": "-1"}, "DISPATCH_WORKERS must be"},
		{"no radius", map[string]string{"DISPATCH_RADIUS_M": "0"}, "DISPATCH_RADIUS_M must be"},
		{"radius that shrinks", map[string]string{"DISPATCH_RADIUS_M": "9000"}, "DISPATCH_MAX_RADIUS_M must not be smaller"},
		{"surge radius that shrinks", map[string]string{"DISPATCH_SURGE_RADIUS_M": "7000"}, "DISPATCH_SURGE_RADIUS_M must not be smaller"},
		{"daily limit", map[string]string{"LLM_DAILY_LIMIT": "-1"}, "LLM_DAILY_LIMIT must be"},
		{"offer ttl", map[string]string{"OFFER_TTL": "0s"}, "OFFER_TTL must be"},
		{"offline after", map[string]string{"OFFLINE_AFTER": "60"}, "OFFLINE_AFTER must be"},
		{"shutdown timeout", map[string]string{"SHUTDOWN_TIMEOUT": "15"}, "SHUTDOWN_TIMEOUT must be"},
		{"admin email alone", map[string]string{"ADMIN_EMAIL": "ops@example.com"}, "must be set together"},
		{"weak admin password", map[string]string{"ADMIN_EMAIL": "ops@example.com", "ADMIN_PASSWORD": "short"}, "ADMIN_PASSWORD must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(tt.env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want a message containing %q", err, tt.want)
			}
		})
	}
}

func TestLoadNeverPrintsSecrets(t *testing.T) {
	_, err := Load(env(map[string]string{
		"DATABASE_URL":   "postgres://u:hunter2-db@local host/db",
		"JWT_SECRET":     "hunter2-jwt",
		"ADMIN_EMAIL":    "ops@example.com",
		"ADMIN_PASSWORD": "hunter2-ad",
	}))
	if err == nil {
		t.Fatal("bad values were accepted")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the message leaks a secret:\n%v", err)
	}
}
