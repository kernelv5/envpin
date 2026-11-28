package api

import (
	"bytes"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	apispec "github.com/kernelv5/envpin/api"
	"github.com/kernelv5/envpin/internal/wire"
	"gopkg.in/yaml.v3"
)

// openapiRoutes is the REST routes table of docs/architecture.md (every row, including the
// routes implemented later: import, export, audit, backup, restore). Paths are relative to /api/v1.
var openapiRoutes = []struct{ method, path string }{
	{"GET", "/health"}, {"GET", "/version"}, {"GET", "/openapi.yaml"}, {"GET", "/ping"},
	{"POST", "/auth/login"}, {"POST", "/auth/logout"}, {"GET", "/auth/session"},
	{"GET", "/workspaces"}, {"POST", "/workspaces"}, {"DELETE", "/workspaces/{ws}"},
	{"GET", "/workspaces/{ws}/items"},
	{"GET", "/workspaces/{ws}/items/{key}"}, {"PUT", "/workspaces/{ws}/items/{key}"}, {"DELETE", "/workspaces/{ws}/items/{key}"},
	{"GET", "/workspaces/{ws}/items/{key}/versions"}, {"POST", "/workspaces/{ws}/items/{key}/rollback"},
	{"POST", "/workspaces/{ws}/import"}, {"GET", "/workspaces/{ws}/export"},
	{"POST", "/env"},
	{"GET", "/users"}, {"POST", "/users"}, {"DELETE", "/users/{id}"},
	{"POST", "/users/{id}/password"},
	{"GET", "/users/{id}/grants"}, {"POST", "/users/{id}/grants"}, {"DELETE", "/users/{id}/grants/{ws}"},
	{"GET", "/tokens"}, {"POST", "/tokens"}, {"DELETE", "/tokens/{id}"},
	{"GET", "/settings"}, {"PUT", "/settings"},
	{"GET", "/server"},
	{"GET", "/audit"},
	{"POST", "/backup"}, {"POST", "/restore"},
}

var openapiMethods = map[string]bool{"get": true, "put": true, "post": true, "delete": true, "patch": true, "options": true, "head": true, "trace": true}

func asMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[fmt.Sprint(k)] = val
		}
		return out, true
	}
	return nil, false
}

// resolvePointer follows a local JSON pointer ("#/a/b") from the document root.
func resolvePointer(doc map[string]any, ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	var cur any = doc
	for _, seg := range strings.Split(ref[2:], "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		m, ok := asMap(cur)
		if !ok {
			return nil, false
		}
		if cur, ok = m[seg]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// walkRefs calls fn for every "$ref" string in v.
func walkRefs(v any, fn func(string)) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			walkRefs(e, fn)
		}
	default:
		m, ok := asMap(v)
		if !ok {
			return
		}
		for k, val := range m {
			if s, isStr := val.(string); isStr && k == "$ref" {
				fn(s)
				continue
			}
			walkRefs(val, fn)
		}
	}
}

func loadOpenAPI(t *testing.T) (map[string]any, []byte) {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(apispec.Spec, &doc); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	return doc, apispec.Spec
}

func TestOpenAPIDocument(t *testing.T) {
	doc, _ := loadOpenAPI(t)

	if doc["openapi"] != "3.0.3" {
		t.Fatalf("openapi = %v, want 3.0.3", doc["openapi"])
	}
	info, _ := asMap(doc["info"])
	if info["title"] != "envpin" || info["version"] != "1.0.0" {
		t.Fatalf("info = %v", info)
	}
	if lic, _ := asMap(info["license"]); lic["name"] != "Apache-2.0" {
		t.Fatalf("license = %v", info["license"])
	}
	servers, _ := doc["servers"].([]any)
	if len(servers) == 0 {
		t.Fatal("no servers")
	}
	if s, _ := asMap(servers[0]); s["url"] != "http://127.0.0.1:7700" {
		t.Fatalf("server = %v", servers[0])
	}

	paths, ok := asMap(doc["paths"])
	if !ok {
		t.Fatal("no paths")
	}
	for _, r := range openapiRoutes {
		full := "/api/v1" + r.path
		item, ok := asMap(paths[full])
		if !ok {
			t.Errorf("path %s missing from document", full)
			continue
		}
		if _, ok := item[strings.ToLower(r.method)]; !ok {
			t.Errorf("%s %s missing from document", r.method, full)
		}
	}

	// Every $ref resolves, and every operation id is unique.
	walkRefs(doc, func(ref string) {
		if _, ok := resolvePointer(doc, ref); !ok {
			t.Errorf("unresolved $ref %q", ref)
		}
	})
	seenOp := map[string]bool{}
	tmpl := regexp.MustCompile(`\{([^}]+)\}`)
	for path, raw := range paths {
		item, _ := asMap(raw)
		pathParams := []any{}
		if pp, ok := item["parameters"].([]any); ok {
			pathParams = pp
		}
		for method, rawOp := range item {
			if !openapiMethods[method] {
				continue
			}
			op, _ := asMap(rawOp)
			id, _ := op["operationId"].(string)
			if id == "" || seenOp[id] {
				t.Errorf("%s %s: operationId %q missing or duplicated", method, path, id)
			}
			seenOp[id] = true
			if _, ok := op["responses"]; !ok {
				t.Errorf("%s %s: no responses", method, path)
			}
			// Each {placeholder} in the path needs a matching in: path parameter.
			declared := map[string]bool{}
			for _, p := range append(append([]any{}, pathParams...), opParams(op)...) {
				pm, _ := asMap(p)
				if ref, ok := pm["$ref"].(string); ok {
					v, _ := resolvePointer(doc, ref)
					pm, _ = asMap(v)
				}
				if pm["in"] == "path" {
					name, _ := pm["name"].(string)
					declared[name] = true
				}
			}
			for _, m := range tmpl.FindAllStringSubmatch(path, -1) {
				if !declared[m[1]] {
					t.Errorf("%s %s: path parameter {%s} is not declared", method, path, m[1])
				}
			}
		}
	}
}

func opParams(op map[string]any) []any {
	p, _ := op["parameters"].([]any)
	return p
}

// openapiOp returns the operation object at method+path (path without the /api/v1 prefix).
func openapiOp(t *testing.T, doc map[string]any, method, path string) map[string]any {
	t.Helper()
	paths, _ := asMap(doc["paths"])
	item, _ := asMap(paths["/api/v1"+path])
	op, ok := asMap(item[strings.ToLower(method)])
	if !ok {
		t.Fatalf("%s %s not in document", method, path)
	}
	return op
}

// openapiContent returns the media types of a requestBody or response object.
func openapiContent(t *testing.T, obj map[string]any) map[string]any {
	t.Helper()
	c, ok := asMap(obj["content"])
	if !ok {
		t.Fatalf("no content in %v", obj)
	}
	return c
}

// openapiSchema resolves a $ref or inline schema object.
func openapiSchema(t *testing.T, doc map[string]any, s any) map[string]any {
	t.Helper()
	m, _ := asMap(s)
	if ref, ok := m["$ref"].(string); ok {
		v, ok := resolvePointer(doc, ref)
		if !ok {
			t.Fatalf("unresolved %s", ref)
		}
		m, _ = asMap(v)
	}
	return m
}

// TestOpenAPIReflectsHandlers pins the parts of the document that must match the real
// handlers (import/export, backup/restore, audit query, error codes, 429 and 405).
func TestOpenAPIReflectsHandlers(t *testing.T) {
	doc, _ := loadOpenAPI(t)

	// Restore takes a raw octet-stream body, never multipart, with the passphrase header.
	restore := openapiOp(t, doc, "POST", "/restore")
	if got := openapiContent(t, openapiSchema(t, doc, restore["requestBody"])); len(got) != 1 || got["application/octet-stream"] == nil {
		t.Fatalf("restore request content = %v, want only application/octet-stream", keysOf(got))
	}
	hdrOK := false
	for _, p := range opParams(restore) {
		pm := openapiSchema(t, doc, p)
		if pm["name"] == "X-Backup-Passphrase" && pm["in"] == "header" && pm["required"] == true {
			hdrOK = true
		}
	}
	if !hdrOK {
		t.Fatal("restore lacks the required X-Backup-Passphrase header parameter")
	}

	// Backup passphrase bounds: 8 to 1024 characters.
	bj, _ := asMap(openapiContent(t, openapiSchema(t, doc, openapiOp(t, doc, "POST", "/backup")["requestBody"])))
	backupSchema := openapiSchema(t, doc, mustMap(t, bj["application/json"])["schema"])
	pp, _ := asMap(openapiSchema(t, doc, mustMap(t, backupSchema["properties"])["passphrase"]))
	if pp["minLength"] != 8 || pp["maxLength"] != 1024 {
		t.Errorf("backup passphrase bounds = %v..%v, want 8..1024", pp["minLength"], pp["maxLength"])
	}

	// Import accepts text and JSON bodies; export answers text or JSON.
	imp := openapiOp(t, doc, "POST", "/workspaces/{ws}/import")
	if c := openapiContent(t, openapiSchema(t, doc, imp["requestBody"])); c["text/plain"] == nil || c["application/json"] == nil {
		t.Fatalf("import request content = %v", keysOf(c))
	}
	res := openapiSchema(t, doc, mustMap(t, openapiOp(t, doc, "POST", "/workspaces/{ws}/import")["responses"])["200"])
	rs := openapiSchema(t, doc, mustMap(t, openapiContent(t, res)["application/json"])["schema"])
	props := mustMap(t, rs["properties"])
	for _, f := range []string{"unchanged", "warnings", "imported", "updated", "skipped"} {
		if props[f] == nil {
			t.Errorf("ImportResult lacks %q", f)
		}
	}
	exp := openapiOp(t, doc, "GET", "/workspaces/{ws}/export")
	if c := openapiContent(t, openapiSchema(t, doc, mustMap(t, exp["responses"])["200"])); c["text/plain"] == nil || c["application/json"] == nil {
		t.Fatalf("export response content = %v", keysOf(c))
	}

	// Audit query: result and limit parameters exist.
	auditParams := map[string]bool{}
	for _, p := range opParams(openapiOp(t, doc, "GET", "/audit")) {
		auditParams[openapiSchema(t, doc, p)["name"].(string)] = true
	}
	for _, want := range []string{"since", "until", "user", "token", "workspace", "key", "action", "result", "limit"} {
		if !auditParams[want] {
			t.Errorf("audit query parameter %q missing", want)
		}
	}

	// Error codes: the spec enum is exactly the wire constants.
	comp := mustMap(t, doc["components"])
	schemas := mustMap(t, comp["schemas"])
	code := mustMap(t, mustMap(t, mustMap(t, schemas["ErrorDetail"])["properties"])["code"])
	got := map[string]bool{}
	for _, v := range code["enum"].([]any) {
		got[v.(string)] = true
	}
	want := []string{wire.CodeBadRequest, wire.CodeUnauthorized, wire.CodeForbidden, wire.CodeNotFound,
		wire.CodeMethodNotAllowed, wire.CodeConflict, wire.CodeTooLarge, wire.CodeRateLimited, wire.CodeInternal}
	if len(got) != len(want) {
		t.Errorf("error code enum = %v, want %v", got, want)
	}
	for _, c := range want {
		if !got[c] {
			t.Errorf("error code %q missing from enum", c)
		}
	}

	// 429 carries Retry-After.
	resps := mustMap(t, comp["responses"])
	if h := mustMap(t, mustMap(t, resps["RateLimited"])["headers"]); h["Retry-After"] == nil {
		t.Error("RateLimited response lacks Retry-After")
	}
}

// mustMap converts v to a map or fails the test.
func mustMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := asMap(v)
	if !ok {
		t.Fatalf("expected an object, got %T", v)
	}
	return m
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestOpenAPIServed(t *testing.T) {
	e := newTestEnv(t)
	// Public: no token, no session.
	w := e.doWith("GET", "/api/v1/openapi.yaml", nil, nil)
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); ct != "application/yaml" {
		t.Fatalf("Content-Type = %q, want application/yaml", ct)
	}
	if w.Header().Get("X-Envpin-Version") == "" {
		t.Fatal("X-Envpin-Version header missing")
	}
	if !bytes.Equal(w.Body.Bytes(), apispec.Spec) {
		t.Fatal("served body differs from api/openapi.yaml")
	}
	var doc map[string]any
	if err := yaml.Unmarshal(w.Body.Bytes(), &doc); err != nil || doc["openapi"] != "3.0.3" {
		t.Fatalf("served document: openapi=%v err=%v", doc["openapi"], err)
	}
	// Also public with a bad token: the document never asks for auth.
	wantStatus(t, e.do("epk_not-a-real-token", "GET", "/api/v1/openapi.yaml", nil), http.StatusOK)
}
