package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

const (
	purposeLoad = "load"
	purposeRun  = "run"
	shellJSON   = "json"
)

// env implements POST /api/v1/env: the secrets of a workspace as shell code (load) or as
// JSON for injection into a child process (run). Only type=secret items are returned;
// expired ones are skipped and listed in Skipped. Run-only tokens may only use
// purpose=run with shell=json (the run flow of SPEC 8).
func (a *API) env(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in wire.EnvRequest
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, "env.load", in.Workspace, "", err)
		return
	}
	ws := in.Workspace
	if ws == "" {
		ws = store.DefaultWorkspace
	}
	purpose := in.Purpose
	if purpose == "" {
		purpose = purposeLoad
	}
	action := "env." + purpose
	if purpose != purposeLoad && purpose != purposeRun {
		a.failed(w, r, p, "env.load", ws, "", errBad("purpose must be %q or %q", purposeLoad, purposeRun))
		return
	}
	shellName := strings.ToLower(strings.TrimSpace(in.Shell))
	var sh shellquote.Shell
	if shellName != shellJSON {
		var err error
		if sh, err = shellquote.ParseShell(shellName); err != nil {
			a.failed(w, r, p, action, ws, "", errBad("shell must be bash, zsh, powershell or json"))
			return
		}
	}
	if p.RunOnly() && (purpose != purposeRun || shellName != shellJSON) {
		a.deny(w, r, p, action, ws, "", "run-only tokens can only use purpose \"run\" with shell \"json\"")
		return
	}
	need := needRead
	if purpose == purposeRun {
		need = needRun
	}
	if !a.requireAccess(w, r, p, need, action, ws, "") {
		return
	}

	items, err := a.Store.QueryItems(ws, store.Query{Tags: in.Tags, Type: store.TypeSecret})
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })

	now := time.Now()
	out := wire.EnvResponse{Workspace: ws, Keys: []string{}}
	var script strings.Builder
	for _, it := range items {
		// Expired items are skipped with a warning. So is a value holding a NUL byte (legacy
		// data: the store rejects it now), which no process environment can carry.
		if it.Expired(now) || strings.ContainsRune(it.Value, 0) {
			out.Skipped = append(out.Skipped, it.Key)
			continue
		}
		if shellName == shellJSON {
			out.Vars = append(out.Vars, wire.EnvVar{Key: it.Key, Value: it.Value, Sensitive: it.Sensitive})
		} else {
			line, err := shellquote.Export(sh, it.Key, it.Value)
			if err != nil {
				// The message names the key only, never the value.
				a.failed(w, r, p, action, ws, it.Key, errBad("secret %q cannot be exported to a shell: %v", it.Key, err))
				return
			}
			script.WriteString(line)
			script.WriteByte('\n')
		}
		out.Keys = append(out.Keys, it.Key)
	}
	out.Count = len(out.Keys)
	out.Script = script.String()

	detail := fmt.Sprintf("count=%d", out.Count)
	if n := len(out.Skipped); n > 0 {
		detail += fmt.Sprintf(" skipped=%d", n)
	}
	a.ok(r, p, action, ws, "", detail)
	writeJSON(w, http.StatusOK, out)
}
