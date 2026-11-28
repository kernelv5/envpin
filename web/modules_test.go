package web

import (
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"testing"
)

var importFrom = regexp.MustCompile(`(?m)^\s*(?:import|export)\b[^;]*?\bfrom\s+'(\.{1,2}/[^']+)'`)

// TestModuleImportsResolve checks that every relative import in the shipped JavaScript points to
// a file that is embedded (a deleted or renamed module would otherwise only fail in a browser).
func TestModuleImportsResolve(t *testing.T) {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = fs.WalkDir(sub, "js", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") {
			return err
		}
		src, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		for _, m := range importFrom.FindAllStringSubmatch(stripJSComments(string(src)), -1) {
			n++
			target := path.Join(path.Dir(p), m[1])
			if _, err := fs.Stat(sub, target); err != nil {
				t.Errorf("%s imports %q, which is not embedded", p, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 40 {
		t.Fatalf("only %d imports found; the pattern is probably wrong", n)
	}
}

// TestT18ScreensAreServed checks that the import/export, audit log and backup screens (T18)
// replaced their placeholders and that their files are served with the right type.
func TestT18ScreensAreServed(t *testing.T) {
	h := Handler()
	for _, p := range []string{
		"/js/views/importexport.js", "/js/views/audit.js", "/js/views/backup.js", "/js/auditfilter.js",
		"/js/files.js", "/js/passphrase.js", "/js/download.js", "/js/filedrop.js", "/js/display.js",
	} {
		rec := get(t, h, "GET", p)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
			t.Errorf("%s: status %d, type %q", p, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	if rec := get(t, h, "GET", "/js/views/placeholders.js"); rec.Code != http.StatusNotFound {
		t.Errorf("placeholders.js is still served (status %d)", rec.Code)
	}
	sub, _ := fs.Sub(staticFS, "static")
	err := fs.WalkDir(sub, "js", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, "js/test/") {
			return err
		}
		b, _ := fs.ReadFile(sub, p)
		if strings.Contains(strings.ToLower(string(b)), "coming soon") || strings.Contains(string(b), "in a later update") {
			t.Errorf("%s still contains placeholder text", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
