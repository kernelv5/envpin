package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
)

// Audit actions of the MCP tools.
const (
	actListWorkspaces = "mcp.list_workspaces"
	actListItems      = "mcp.list_items"
	actRun            = "mcp.run"
	actGetSecret      = "mcp.get_secret"
	actReadNote       = "mcp.read_note"
)

const runOnlyMsg = "run-only tokens never receive values"

// toolResult is the outcome of one tool call. Structured is also sent as the
// text content (JSON) unless Text is set.
type toolResult struct {
	Text       string
	Structured any
	IsError    bool
}

func errResult(format string, args ...any) *toolResult {
	return &toolResult{Text: fmt.Sprintf(format, args...), IsError: true}
}

func (t *toolResult) wire() map[string]any {
	text := t.Text
	if text == "" && t.Structured != nil {
		if b, err := json.Marshal(t.Structured); err == nil {
			text = string(b)
		}
	}
	out := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": t.IsError,
	}
	if t.Structured != nil && !t.IsError {
		out["structuredContent"] = t.Structured
	}
	return out
}

type toolDef struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

type toolFunc func(s *server, r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError)

var handlers = map[string]toolFunc{
	"list_workspaces":  (*server).listWorkspaces,
	"list_items":       (*server).listItems,
	"run_with_secrets": (*server).runWithSecrets,
	"get_secret":       (*server).getSecret,
	"read_note":        (*server).readNote,
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func tagsProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func toolDefs() []toolDef {
	ro := map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}
	return []toolDef{
		{
			Name:  "list_workspaces",
			Title: "List workspaces",
			Description: "List the envpin workspaces this token can use, with the access level of each " +
				"(read, read-write or run). Returns names only, never values.",
			InputSchema: schema(nil, map[string]any{}),
			Annotations: ro,
		},
		{
			Name:  "list_items",
			Title: "List items",
			Description: "List the items of a workspace: key, type, tags, description, whether the value is sensitive and " +
				"whether it has expired. Never returns values. Use this to discover which keys exist, then use " +
				"run_with_secrets to use them.",
			InputSchema: schema([]string{"workspace"}, map[string]any{
				"workspace": strProp("Workspace name."),
				"tags":      tagsProp("Only items that carry ALL of these tags."),
				"type":      map[string]any{"type": "string", "enum": []string{store.TypeSecret, store.TypeNote}, "description": "Only items of this type."},
			}),
			Annotations: ro,
		},
		{
			Name:  "run_with_secrets",
			Title: "Run a command with secrets",
			Description: "PREFERRED way to use secrets: run a command on the ep server machine with the workspace's secrets " +
				"injected as environment variables, and get its exit code, stdout and stderr. Any secret value in the output " +
				"is replaced by [REDACTED:KEY], so you never see the values. The command is split into arguments and " +
				"executed directly, NOT through a shell: pipes, redirects, &&, ; and $VARIABLE expansion do not work " +
				"(use quotes for arguments with spaces). Only secrets (not notes) that are not expired are injected. " +
				"Disabled unless the server sets mcp.allow_run, and may be limited to an allowlist of commands.",
			InputSchema: schema([]string{"command", "workspace"}, map[string]any{
				"command":   strProp("Command line, e.g. \"npm test\" or \"pytest -k login\". Run without a shell."),
				"workspace": strProp("Workspace whose secrets are injected."),
				"tags":      tagsProp("Inject only secrets that carry ALL of these tags."),
				"cwd":       strProp("Absolute path of an existing directory on the server to run in."),
				"timeout_s": map[string]any{"type": "integer", "minimum": 1, "maximum": maxTimeoutS, "default": defaultTimeoutS, "description": "Seconds before the command is killed."},
			}),
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
		},
		{
			Name:  "get_secret",
			Title: "Get a secret value",
			Description: "Return the plain value of one secret. Avoid this: it puts the value into your context. " +
				"Prefer run_with_secrets. Not available to run-only tokens.",
			InputSchema: schema([]string{"workspace", "key"}, map[string]any{
				"workspace": strProp("Workspace name."),
				"key":       strProp("Secret key, e.g. DB_PASSWORD."),
			}),
			Annotations: ro,
		},
		{
			Name:        "read_note",
			Title:       "Read a note",
			Description: "Return the text of a note item. Not available to run-only tokens.",
			InputSchema: schema([]string{"workspace", "title"}, map[string]any{
				"workspace": strProp("Workspace name."),
				"title":     strProp("Title of the note."),
			}),
			Annotations: ro,
		},
	}
}

func (s *server) callTool(r *http.Request, p *auth.Principal, params json.RawMessage) (any, *rpcError) {
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decodeParams(params, &in); err != nil || in.Name == "" {
		return nil, &rpcError{codeInvalidParams, "invalid params: name is required"}
	}
	fn, ok := handlers[in.Name]
	if !ok {
		return nil, &rpcError{codeInvalidParams, "unknown tool: " + clipStr(in.Name, 64)}
	}
	res, rerr := fn(s, r, p, in.Arguments)
	if rerr != nil {
		return nil, rerr
	}
	return res.wire(), nil
}

// parseArgs decodes tool arguments. Wrong types are protocol errors (-32602);
// the message names the field, never the content.
func parseArgs(raw json.RawMessage, v any) *rpcError {
	if err := decodeParams(raw, v); err != nil {
		var ute *json.UnmarshalTypeError
		if errors.As(err, &ute) {
			return &rpcError{codeInvalidParams, fmt.Sprintf("invalid params: argument %q has the wrong type (expected %s)", ute.Field, ute.Type)}
		}
		return &rpcError{codeInvalidParams, "invalid params: arguments must be a JSON object"}
	}
	return nil
}

// Access levels checked by access.
const (
	needSee = iota
	needRun
	needRead
)

// access checks that p may use workspace ws at the given level. On failure it audits
// the attempt and returns the tool error to send. A workspace the caller cannot see
// answers the same as one that does not exist.
func (s *server) access(r *http.Request, p *auth.Principal, action string, need int, ws, key string) *toolResult {
	if ws == "" {
		s.rec.Record(r, p, action, ws, key, audit.ResultError, "missing workspace")
		return errResult("workspace is required")
	}
	if !p.CanSeeWorkspace(ws) {
		s.rec.Record(r, p, action, ws, key, audit.ResultDenied, "not visible")
		return errResult("workspace not found")
	}
	ok, err := s.st.WorkspaceExists(ws)
	if err != nil {
		return s.internal(r, p, action, ws, key, err)
	}
	if !ok {
		s.rec.Record(r, p, action, ws, key, audit.ResultError, "workspace not found")
		return errResult("workspace not found")
	}
	switch need {
	case needRead:
		if p.RunOnly() {
			s.rec.Record(r, p, action, ws, key, audit.ResultDenied, "run-only token")
			return errResult("%s", runOnlyMsg)
		}
		if !p.CanRead(ws) {
			s.rec.Record(r, p, action, ws, key, audit.ResultDenied, "no read access")
			return errResult("no read access to this workspace")
		}
	case needRun:
		if !p.CanRun(ws) {
			s.rec.Record(r, p, action, ws, key, audit.ResultDenied, "no run access")
			return errResult("no access to this workspace")
		}
	}
	return nil
}

// internal logs err (store errors carry no values), audits and returns a generic tool error.
func (s *server) internal(r *http.Request, p *auth.Principal, action, ws, key string, err error) *toolResult {
	s.logf("%s failed: %v", action, err)
	s.rec.Record(r, p, action, ws, key, audit.ResultError, "internal error")
	return errResult("internal error")
}

// storeErr maps a store lookup failure to a tool error.
func (s *server) storeErr(r *http.Request, p *auth.Principal, action, ws, key string, err error, what string) *toolResult {
	if errors.Is(err, store.ErrNotFound) {
		s.rec.Record(r, p, action, ws, key, audit.ResultError, "not found")
		return errResult("%s not found", what)
	}
	return s.internal(r, p, action, ws, key, err)
}

func (s *server) listWorkspaces(r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError) {
	var in struct{}
	if rerr := parseArgs(args, &in); rerr != nil {
		return nil, rerr
	}
	all, err := s.st.ListWorkspaces()
	if err != nil {
		return s.internal(r, p, actListWorkspaces, "", "", err), nil
	}
	type wsOut struct {
		Name      string `json:"name"`
		Access    string `json:"access"`
		ItemCount int    `json:"item_count"`
	}
	list := []wsOut{}
	for _, ws := range all {
		if !p.CanSeeWorkspace(ws.Name) {
			continue
		}
		access := "run"
		switch {
		case p.CanWrite(ws.Name):
			access = auth.GrantReadWrite
		case p.CanRead(ws.Name):
			access = auth.GrantRead
		}
		list = append(list, wsOut{Name: ws.Name, Access: access, ItemCount: ws.ItemCount})
	}
	s.rec.Record(r, p, actListWorkspaces, "", "", audit.ResultOK, fmt.Sprintf("count=%d", len(list)))
	return &toolResult{Structured: map[string]any{"workspaces": list}}, nil
}

// itemMeta is the metadata of one item. It deliberately has no value field.
type itemMeta struct {
	Key         string     `json:"key"`
	Type        string     `json:"type"`
	Tags        []string   `json:"tags"`
	Description string     `json:"description,omitempty"`
	Sensitive   bool       `json:"sensitive"`
	Expired     bool       `json:"expired"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

func (s *server) listItems(r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError) {
	var in struct {
		Workspace string   `json:"workspace"`
		Tags      []string `json:"tags"`
		Type      string   `json:"type"`
	}
	if rerr := parseArgs(args, &in); rerr != nil {
		return nil, rerr
	}
	if in.Type != "" && in.Type != store.TypeSecret && in.Type != store.TypeNote {
		s.rec.Record(r, p, actListItems, in.Workspace, "", audit.ResultError, "bad type")
		return errResult("type must be %q or %q", store.TypeSecret, store.TypeNote), nil
	}
	if e := s.access(r, p, actListItems, needSee, in.Workspace, ""); e != nil {
		return e, nil
	}
	items, err := s.st.QueryItems(in.Workspace, store.Query{Tags: in.Tags, Type: in.Type})
	if err != nil {
		return s.storeErr(r, p, actListItems, in.Workspace, "", err, "workspace"), nil
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	now := s.now()
	out := make([]itemMeta, 0, len(items))
	for i := range items {
		it := &items[i]
		tags := it.Tags
		if tags == nil {
			tags = []string{}
		}
		out = append(out, itemMeta{
			Key: it.Key, Type: it.Type, Tags: tags, Description: it.Description,
			Sensitive: it.Sensitive, Expired: it.Expired(now), ExpiresAt: it.ExpiresAt,
		})
		it.Value = "" // metadata only: drop the decrypted value at once
	}
	s.rec.Record(r, p, actListItems, in.Workspace, "", audit.ResultOK, fmt.Sprintf("count=%d", len(out)))
	return &toolResult{Structured: map[string]any{"workspace": in.Workspace, "count": len(out), "items": out}}, nil
}

func (s *server) getSecret(r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError) {
	var in struct {
		Workspace string `json:"workspace"`
		Key       string `json:"key"`
	}
	if rerr := parseArgs(args, &in); rerr != nil {
		return nil, rerr
	}
	if e := s.access(r, p, actGetSecret, needRead, in.Workspace, in.Key); e != nil {
		return e, nil
	}
	if in.Key == "" {
		s.rec.Record(r, p, actGetSecret, in.Workspace, "", audit.ResultError, "missing key")
		return errResult("key is required"), nil
	}
	it, err := s.st.GetItem(in.Workspace, in.Key)
	if err != nil {
		return s.storeErr(r, p, actGetSecret, in.Workspace, in.Key, err, "item"), nil
	}
	if it.Type != store.TypeSecret {
		s.rec.Record(r, p, actGetSecret, in.Workspace, in.Key, audit.ResultError, "not a secret")
		return errResult("item %q is a note: use read_note", in.Key), nil
	}
	s.rec.Record(r, p, actGetSecret, in.Workspace, in.Key, audit.ResultOK, "")
	return &toolResult{
		Text: it.Value,
		Structured: map[string]any{
			"workspace": in.Workspace, "key": it.Key, "value": it.Value, "expired": it.Expired(s.now()),
		},
	}, nil
}

func (s *server) readNote(r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError) {
	var in struct {
		Workspace string `json:"workspace"`
		Title     string `json:"title"`
	}
	if rerr := parseArgs(args, &in); rerr != nil {
		return nil, rerr
	}
	if e := s.access(r, p, actReadNote, needRead, in.Workspace, in.Title); e != nil {
		return e, nil
	}
	if in.Title == "" {
		s.rec.Record(r, p, actReadNote, in.Workspace, "", audit.ResultError, "missing title")
		return errResult("title is required"), nil
	}
	it, err := s.st.GetItem(in.Workspace, in.Title)
	if err != nil {
		return s.storeErr(r, p, actReadNote, in.Workspace, in.Title, err, "note"), nil
	}
	if it.Type != store.TypeNote {
		s.rec.Record(r, p, actReadNote, in.Workspace, in.Title, audit.ResultError, "not a note")
		return errResult("item %q is not a note: use get_secret", in.Title), nil
	}
	s.rec.Record(r, p, actReadNote, in.Workspace, in.Title, audit.ResultOK, "")
	return &toolResult{
		Text:       it.Value,
		Structured: map[string]any{"workspace": in.Workspace, "title": it.Key, "text": it.Value},
	}, nil
}
