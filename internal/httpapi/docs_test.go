package httpapi_test

import (
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
)

func newListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// routes lists "METHOD /path" for every registered route except the docs page
// and its files, which the spec does not describe.
func routes(t *testing.T, r chi.Routes) []string {
	t.Helper()
	var out []string
	err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route != "/docs" && !strings.HasPrefix(route, "/docs/") {
			out = append(out, method+" "+route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func documented(spec *openapi3.T) []string {
	var out []string
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			out = append(out, method+" "+path)
		}
	}
	return out
}

// missing returns what is in want but not in have.
func missing(want, have []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}

func loadSpec(t *testing.T, a *api) *openapi3.T {
	t.Helper()
	rec := a.do(t, "GET", "/docs/openapi.yaml", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
	spec, err := openapi3.NewLoader().LoadFromData(rec.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatalf("openapi.yaml is not valid: %v", err)
	}
	return spec
}

func TestEveryRouteIsDocumented(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	spec, registered := documented(loadSpec(t, a)), routes(t, a.router)
	if len(registered) == 0 {
		t.Fatal("found no routes, so this test proves nothing")
	}
	if m := missing(registered, spec); len(m) > 0 {
		t.Errorf("routes missing from openapi.yaml: %v", m)
	}
	if m := missing(spec, registered); len(m) > 0 {
		t.Errorf("openapi.yaml describes routes that don't exist: %v", m)
	}

	// The check itself must notice a route nobody documented.
	a.router.Get("/api/undocumented/{id}", func(http.ResponseWriter, *http.Request) {})
	if m := missing(routes(t, a.router), spec); !slices.Equal(m, []string{"GET /api/undocumented/{id}"}) {
		t.Errorf("an undocumented route went unnoticed: %v", m)
	}
}

func TestDocsPageLoadsNothingFromOutside(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	rec := a.do(t, "GET", "/docs", "", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("got %d, %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("Content-Security-Policy is %q", csp)
	}
	assets := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(rec.Body.String(), -1)
	if len(assets) < 3 {
		t.Fatalf("found only %d assets", len(assets))
	}
	for _, m := range assets {
		if m[1] == "data:," {
			continue
		}
		if !strings.HasPrefix(m[1], "/docs/") {
			t.Errorf("%s is not served by us", m[1])
			continue
		}
		if asset := a.do(t, "GET", m[1], "", ""); asset.Code != http.StatusOK || asset.Body.Len() == 0 {
			t.Errorf("%s: got %d, %d bytes", m[1], asset.Code, asset.Body.Len())
		}
	}
}
