// Package web serves the embedded single-page web UI (plain HTML, CSS and JavaScript,
// no build step). Mount the handler returned by Handler at "/".
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed static
var staticFS embed.FS

// asset is one embedded file, loaded once at startup.
type asset struct {
	body        []byte
	contentType string
	etag        string
}

// contentTypes maps file extensions to explicit Content-Type values. Setting them here keeps
// the result independent of the operating system's MIME database (notably on Windows, where
// .js can be reported as text/plain).
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".txt":   "text/plain; charset=utf-8",
	".map":   "application/json; charset=utf-8",
	".woff2": "font/woff2",
}

// Handler returns the handler for the embedded web UI. Existing files are served with the
// right Content-Type; paths without a file extension that match no file fall back to
// index.html (client-side routing); missing paths with an extension get 404; directories are
// never listed. Only GET and HEAD are accepted.
func Handler() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embed directive guarantees the directory exists
	}
	assets := map[string]*asset{}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || hidden(p) {
			return nil
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		ct, ok := contentTypes[strings.ToLower(path.Ext(p))]
		if !ok {
			ct = "application/octet-stream"
		}
		sum := sha256.Sum256(b)
		assets[p] = &asset{body: b, contentType: ct, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
		return nil
	})
	if err != nil {
		panic(err)
	}
	index := assets["index.html"]
	if index == nil {
		panic("web: static/index.html is missing")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Clean() resolves ".." so the lookup can never leave the embedded tree.
		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")
		if name == "" {
			name = "index.html"
		}
		a := assets[name]
		if a == nil {
			// API and MCP namespaces and anything that looks like a file are real 404s.
			if clean == "/api" || strings.HasPrefix(clean, "/api/") || clean == "/mcp" ||
				strings.HasPrefix(clean, "/mcp/") || path.Ext(clean) != "" {
				http.NotFound(w, r)
				return
			}
			a = index
		}
		h := w.Header()
		h.Set("Content-Type", a.contentType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", a.etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
	})
}

// hidden reports files that are embedded but never served (the JS unit tests).
func hidden(p string) bool {
	return strings.HasPrefix(p, "js/test/")
}
