package httpapi

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"
)

// pagePaths are the pages of the frontend: web/DESIGN.md, and /login. All of them are
// one HTML file, whose script looks at the path. Everything else that is unknown stays
// a 404 in JSON.
var pagePaths = []string{"/", "/login", "/orders/{id}", "/demo", "/rider", "/restaurant", "/ops"}

// pagePolicy allows what the pages need and nothing else: their own files, and map
// tiles. MapLibre draws images from blobs and data URLs.
const pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
	"img-src 'self' data: blob:; worker-src 'self'; connect-src 'self' https://tiles.openfreemap.org; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// mountPages serves the built frontend. Every file gets a route of its own, so a file
// that doesn't exist is the usual 404 and no path can lead outside.
func mountPages(r chi.Router, files fs.FS) error {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return err
	}
	page := func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		// It names the files of this version. An old copy would ask for files that are gone.
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", pagePolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(index)
	}
	for _, p := range pagePaths {
		r.Get(p, page)
	}
	return fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "index.html" || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		r.Get("/"+name, asset(files, name))
		return nil
	})
}

func asset(files fs.FS, name string) http.HandlerFunc {
	cache := "public, max-age=3600"
	if strings.HasPrefix(name, "assets/") { // Vite puts a hash in these names
		cache = "public, max-age=31536000, immutable"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if kind := contentType(name); kind != "" {
			h.Set("Content-Type", kind)
		}
		h.Set("Cache-Control", cache)
		h.Set("X-Content-Type-Options", "nosniff")
		// MapLibre's worker is a script of its own, and gets its policy from here.
		h.Set("Content-Security-Policy", pagePolicy)
		http.ServeFileFS(w, r, files, name)
	}
}

// contentType doesn't leave it to the system's table: the container has none, and Go
// itself doesn't know fonts.
func contentType(name string) string {
	switch ext := path.Ext(name); ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".webp":
		return "image/webp"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	default:
		return mime.TypeByExtension(ext)
	}
}
