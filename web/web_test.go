package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := Handler()
	index := get(t, h, http.MethodGet, "/").Body.String()
	if !strings.Contains(index, `id="root"`) {
		t.Fatalf("index.html not served at /: %q", index)
	}

	tests := []struct {
		name       string
		method     string
		target     string
		status     int
		ctPrefix   string
		bodyIsHome bool
	}{
		{"root", "GET", "/", 200, "text/html", true},
		{"index file", "GET", "/index.html", 200, "text/html", true},
		{"spa route", "GET", "/w/dev/items", 200, "text/html", true},
		{"spa deep route", "GET", "/w/dev/notes/My%20note/edit", 200, "text/html", true},
		{"spa trailing slash", "GET", "/users/", 200, "text/html", true},
		{"directory is not listed", "GET", "/js", 200, "text/html", true},
		{"directory with slash", "GET", "/js/", 200, "text/html", true},
		{"views dir", "GET", "/js/views/", 200, "text/html", true},
		{"js", "GET", "/js/app.js", 200, "text/javascript", false},
		{"nested js", "GET", "/js/views/login.js", 200, "text/javascript", false},
		{"css", "GET", "/css/app.css", 200, "text/css", false},
		{"svg", "GET", "/favicon.svg", 200, "image/svg+xml", false},
		{"missing js", "GET", "/js/nope.js", 404, "", false},
		{"missing css", "GET", "/css/nope.css", 404, "", false},
		{"missing asset in static", "GET", "/static/app.js", 404, "", false},
		{"missing image", "GET", "/img/logo.png", 404, "", false},
		{"api path is never the SPA", "GET", "/api/v1/unknown", 404, "", false},
		{"mcp path is never the SPA", "GET", "/mcp", 404, "", false},
		{"js tests are not served", "GET", "/js/test/markdown.test.mjs", 404, "", false},
		{"traversal", "GET", "/../go.mod", 404, "", false},
		{"traversal encoded", "GET", "/%2e%2e/%2e%2e/go.mod", 404, "", false},
		{"head", "HEAD", "/js/app.js", 200, "text/javascript", false},
		{"post rejected", "POST", "/", 405, "", false},
		{"delete rejected", "DELETE", "/js/app.js", 405, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, h, tc.method, tc.target)
			if rec.Code != tc.status {
				t.Fatalf("%s %s: status %d, want %d", tc.method, tc.target, rec.Code, tc.status)
			}
			if tc.ctPrefix != "" && !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.ctPrefix) {
				t.Errorf("Content-Type %q, want prefix %q", rec.Header().Get("Content-Type"), tc.ctPrefix)
			}
			if tc.method == "GET" && tc.status == 200 {
				if got := rec.Body.String() == index; got != tc.bodyIsHome {
					t.Errorf("served index.html = %v, want %v", got, tc.bodyIsHome)
				}
				if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Errorf("missing nosniff")
				}
			}
			if tc.status == 404 && strings.Contains(rec.Body.String(), "<html") {
				t.Errorf("404 body must not be the SPA page")
			}
		})
	}
}

func TestJSContentTypeExact(t *testing.T) {
	rec := get(t, Handler(), "GET", "/js/app.js")
	if got := rec.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestETagConditionalRequest(t *testing.T) {
	h := Handler()
	first := get(t, h, "GET", "/css/app.css")
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	req := httptest.NewRequest("GET", "/css/app.css", nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status %d, want 304", rec.Code)
	}
}

// TestNoInlineCodeOrThirdParty enforces the CSP rules on everything we ship: no inline
// scripts/styles/handlers, no innerHTML-style sinks, no eval, no remote resources.
func TestNoInlineCodeOrThirdParty(t *testing.T) {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		t.Fatal(err)
	}
	inlineHandler := regexp.MustCompile(`(?i)<[a-z][^>]*\son[a-z]+\s*=`)
	styleAttr := regexp.MustCompile(`(?i)<[a-z][^>]*\sstyle\s*=`)
	inlineScript := regexp.MustCompile(`(?is)<script(\s[^>]*)?>[^<]*\S[^<]*</script>`)
	remote := regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//`)
	cssURL := regexp.MustCompile(`(?i)url\(\s*["']?(https?:)?//`)
	sinks := regexp.MustCompile(`\.(innerHTML|outerHTML)\b|insertAdjacentHTML|document\.write|\beval\s*\(|new\s+Function\s*\(|Math\.random`)
	storage := regexp.MustCompile(`(localStorage|sessionStorage)\.setItem\(\s*([^,)]+)`)

	n := 0
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		s := string(b)
		if ext := path.Ext(p); ext == ".js" || ext == ".mjs" {
			s = stripJSComments(s)
		}
		isTest := strings.HasPrefix(p, "js/test/")
		switch path.Ext(p) {
		case ".html":
			for name, re := range map[string]*regexp.Regexp{"inline handler": inlineHandler, "style attribute": styleAttr, "inline script": inlineScript, "remote resource": remote} {
				if re.MatchString(s) {
					t.Errorf("%s: contains %s", p, name)
				}
			}
		case ".css":
			if cssURL.MatchString(s) || strings.Contains(s, "@import") {
				t.Errorf("%s: remote or imported CSS", p)
			}
		case ".js", ".mjs":
			if isTest {
				return nil
			}
			if m := sinks.FindString(s); m != "" {
				t.Errorf("%s: forbidden construct %q", p, m)
			}
			for _, m := range storage.FindAllStringSubmatch(s, -1) {
				if !strings.Contains(m[2], "KEY") && !strings.Contains(m[2], "envpin-theme") {
					t.Errorf("%s: storage write %q (only the theme may be stored)", p, m[0])
				}
			}
			if strings.Contains(s, "https://") && p != "js/markdown.js" {
				t.Errorf("%s: references a remote URL", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("only %d static files found", n)
	}
}

var (
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	lineComment  = regexp.MustCompile(`(?m)(^|[^:\\])//.*$`)
)

// stripJSComments removes comments so that the checks above look at code only (comments are
// allowed to name the constructs they forbid).
func stripJSComments(s string) string {
	s = blockComment.ReplaceAllString(s, "")
	return lineComment.ReplaceAllString(s, "$1")
}
