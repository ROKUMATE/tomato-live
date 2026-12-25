package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/web"
)

var builtPages = fstest.MapFS{
	"index.html":                  {Data: []byte("<!doctype html><title>Tomato Live</title>")},
	".gitkeep":                    {},
	"assets/index-B1x_yZ09.js":    {Data: []byte("1")},
	"assets/worker-B1x_yZ09.mjs":  {Data: []byte("2")},
	"assets/latin-B1x_yZ09.woff2": {Data: []byte("3")},
	"assets/index-B1x_yZ09.css":   {Data: []byte("4")},
	"fonts/OFL.txt":               {Data: []byte("licence")},
	"favicon.svg":                 {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
}

func TestPages(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{pages: builtPages})
	for _, path := range []string{"/", "/login", "/orders/" + uuid.NewString(), "/orders/x", "/demo", "/rider", "/restaurant", "/ops"} {
		rec := a.do(t, "GET", path, "", "")
		h := rec.Header()
		if rec.Code != http.StatusOK || h.Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(rec.Body.String(), "Tomato Live") {
			t.Errorf("%s: got %d, %s", path, rec.Code, h.Get("Content-Type"))
		}
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", path, h)
		}
		policy := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self';", "connect-src 'self' https://tiles.openfreemap.org;", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, want) {
				t.Errorf("%s: the policy lacks %q: %s", path, want, policy)
			}
		}
		if strings.Contains(policy, "unsafe") || strings.Contains(policy, "*") {
			t.Errorf("%s: the policy is too wide: %s", path, policy)
		}
	}
	for path, kind := range map[string]string{
		"/assets/index-B1x_yZ09.js":    "text/javascript; charset=utf-8",
		"/assets/worker-B1x_yZ09.mjs":  "text/javascript; charset=utf-8",
		"/assets/latin-B1x_yZ09.woff2": "font/woff2",
		"/assets/index-B1x_yZ09.css":   "text/css; charset=utf-8",
	} {
		rec := a.do(t, "GET", path, "", "")
		if h := rec.Header(); rec.Code != http.StatusOK || h.Get("Content-Type") != kind || h.Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("%s: got %d %v", path, rec.Code, h)
		}
	}
	for _, path := range []string{"/fonts/OFL.txt", "/favicon.svg"} { // no hash in the name
		if rec := a.do(t, "GET", path, "", ""); rec.Code != http.StatusOK || strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: got %d %v", path, rec.Code, rec.Header())
		}
	}
	// Nothing else became a page.
	for _, path := range []string{
		"/nope", "/orders", "/orders/", "/orders/a/b", "/login/", "/Demo", "/index.html", "/.gitkeep", "/assets", "/assets/", "/assets/gone.js",
		"/assets/../index.html", "/api", "/api/", "/api/nope", "/docs/nope", "/fonts/",
	} {
		assertError(t, a.do(t, "GET", path, "", ""), http.StatusNotFound, "NOT_FOUND")
	}
	assertError(t, a.do(t, "POST", "/login", "", ""), http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
	if rec := a.do(t, "GET", "/docs", "", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "swagger-ui") {
		t.Errorf("/docs: got %d", rec.Code)
	}
}

// `go build` without Node gives a server without pages, not one that fails.
func TestNoPagesWithoutABuild(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for _, path := range []string{"/", "/login", "/demo"} {
		assertError(t, a.do(t, "GET", path, "", ""), http.StatusNotFound, "NOT_FOUND")
	}
}

// When there is a build, it has to be one that can be served.
func TestTheBuildCanBeServed(t *testing.T) {
	t.Parallel()
	files := web.Files()
	if files == nil {
		t.Skip("web/dist is empty: run make web")
	}
	a := newAPIWith(t, options{pages: files})
	rec := a.do(t, "GET", "/", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<div id="root">`) {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	// The policy forbids both.
	if body := rec.Body.String(); strings.Contains(body, "<style") || strings.Contains(body, "<script>") {
		t.Errorf("inline script or style: %s", body)
	}
}
