// Package support answers customers' questions from real order data, and says why
// orders are late: ARCHITECTURE section 10.
//
// A language model may word an answer, but it never states a fact. It writes
// placeholders, and our code fills them in. Whatever goes wrong with the model, a
// template written from the same facts takes over.
package support

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
)

const maxQuestionRunes = 500

// Config is how support behaves.
type Config struct {
	APIKey     string        // "" means templates only
	Model      string        // must know the effort parameter
	DailyLimit int           // requests to the model per UTC day, 0 for none
	Timeout    time.Duration // for all the model does for one answer, 8s when 0
	BaseURL    string        // "" for the real API; tests have a fake one
	KeyPrefix  string        // of every Redis key, so that tests can share a Redis

	// OfflineAfter is how long a rider may be silent before we call them offline.
	OfflineAfter time.Duration
	// Live returns the rider and the ETA of orders, by order id.
	Live func(context.Context, []dbgen.Order) (map[uuid.UUID]orders.Live, error)
}

// Service serves the support and ops endpoints.
type Service struct {
	pool   *pgxpool.Pool
	cfg    Config
	now    clock.Clock
	limits limits
	model  *model // nil without a key
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, rdb *goredis.Client, cfg Config, now clock.Clock) *Service {
	s := &Service{pool: pool, cfg: cfg, now: now, limits: limits{rdb: rdb, prefix: cfg.KeyPrefix, now: now, daily: cfg.DailyLimit}}
	if cfg.APIKey != "" && cfg.DailyLimit > 0 {
		s.model = newModel(cfg)
	}
	return s
}

// Routes adds the endpoints to r, which must already require a token.
func (s *Service) Routes(r chi.Router) {
	r.Post("/support/ask", s.handleAsk)
	r.With(auth.RequireRole(auth.Admin, auth.Viewer)).Get("/ops/delays", s.handleDelays)
}

type askRequest struct {
	Question     string `json:"question"`
	Message      string `json:"message"` // alias
	Query        string `json:"query"`   // alias
	OrderID      string `json:"order_id"`
	OrderIDAlias string `json:"orderId"`
}

type askResponse struct {
	Answer    string   `json:"answer"`
	Facts     facts    `json:"facts"`
	ToolCalls []string `json:"tool_calls"` // what the model called, by name
	Source    string   `json:"source"`
}

const (
	sourceModel    = "llm"
	sourceTemplate = "template"
)

func (s *Service) handleAsk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, _ := auth.PrincipalFrom(ctx) // the route sits behind Authenticate
	var in askRequest
	if err := respond.Decode(w, r, &in); err != nil {
		respond.Error(ctx, w, err)
		return
	}
	question := cmp.Or(strings.TrimSpace(in.Question), strings.TrimSpace(in.Message), strings.TrimSpace(in.Query))
	if n := utf8.RuneCountInString(question); n == 0 || n > maxQuestionRunes {
		respond.Error(ctx, w, respond.Fields{"question": "must have 1 to " + strconv.Itoa(maxQuestionRunes) + " characters"}.Err())
		return
	}

	mayUseModel := s.model != nil
	asked, err := s.limits.question(ctx, caller.ID)
	if err == nil {
		ratelimit.SetHeaders(w, questionsPerMinute, asked.left, asked.all)
	} else {
		slog.WarnContext(ctx, "support can't count questions, so it answers without the model", "error", err)
		mayUseModel = false
	}
	if asked.wait > 0 {
		ratelimit.Refuse(ctx, w, asked.wait,
			"You can ask "+strconv.Itoa(questionsPerMinute)+" questions per minute. Please try again shortly")
		return
	}

	id, found, err := s.orderOf(ctx, caller, in)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	if !found {
		respond.JSON(ctx, w, http.StatusOK, askResponse{
			Answer: noOrderAnswer, Facts: facts{DelayReasons: []reasonCost{}}, ToolCalls: []string{}, Source: sourceTemplate,
		})
		return
	}
	out, err := s.answer(ctx, caller, id, question, mayUseModel)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	respond.JSON(ctx, w, http.StatusOK, out)
}

// orderOf returns the order that a request is about. An id that isn't a UUID can't
// exist.
func (s *Service) orderOf(ctx context.Context, caller auth.Principal, in askRequest) (id uuid.UUID, found bool, err error) {
	raw := strings.TrimSpace(in.OrderID)
	if raw == "" {
		raw = strings.TrimSpace(in.OrderIDAlias)
	}
	if raw == "" {
		return s.newest(ctx, caller)
	}
	if id, err = uuid.Parse(raw); err != nil {
		return uuid.Nil, false, orders.ErrNotFound
	}
	return id, true, nil
}

func (s *Service) answer(ctx context.Context, caller auth.Principal, id uuid.UUID, question string, mayUseModel bool) (askResponse, error) {
	known, err := s.load(ctx, caller, id)
	if err != nil {
		return askResponse{}, err
	}
	asked := intentOf(question)
	out := askResponse{ToolCalls: []string{}, Source: sourceTemplate}
	var text string
	if mayUseModel {
		var problem error
		text, out.ToolCalls, problem = s.model.ask(ctx, s, caller, id, question, func(ctx context.Context, text string) error {
			f, err := s.load(ctx, caller, id)
			if err != nil {
				return nil // the load below fails too, and says why
			}
			return check(text, asked, f)
		})
		// The model took seconds, and the order may have moved on meanwhile. What we
		// say has to be true now.
		if known, err = s.load(ctx, caller, id); err != nil {
			return askResponse{}, err
		}
		if problem == nil {
			problem = check(text, asked, known)
		}
		if problem != nil {
			text = ""
			// Neither the question nor the text belongs in the logs, and the error of the
			// provider may quote them. See describe.
			slog.WarnContext(ctx, "support answers with a template", "order_id", id, "reason", describe(problem))
		}
	}
	if text != "" {
		out.Answer, out.Source = known.fill(text), sourceModel
	} else {
		out.Answer = template(asked, known)
	}
	out.Facts = known
	return out, nil
}

// errDailyLimit means that the model may not be asked again today.
var errDailyLimit = errors.New("the daily limit is reached")
