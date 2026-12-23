package httpapi

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
)

//go:embed openapi.yaml
var openAPISpec []byte

//go:embed docsui
var docsUI embed.FS

// mountDocs serves Swagger UI at /docs. Every file comes from this binary, and
// the content policy stops the page from loading anything from elsewhere.
func mountDocs(r chi.Router) {
	assets, err := fs.Sub(docsUI, "docsui")
	if err != nil {
		panic(err) // unreachable: the directory is embedded above
	}
	files := http.StripPrefix("/docs/", http.FileServerFS(assets))
	page := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		http.ServeFileFS(w, r, assets, "docs.html")
	}
	r.Get("/docs", page)
	r.Get("/docs/", page)
	r.Get("/docs/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(openAPISpec)
	})
	for _, name := range []string{"swagger-ui.css", "swagger-ui-bundle.js", "init.js"} {
		r.Get("/docs/"+name, files.ServeHTTP)
	}
}
