package api

import (
	"net/http"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/wire"
)

// workspaceAccess is the effective access label of p for ws.
func workspaceAccess(p *auth.Principal, ws string) string {
	switch {
	case p.CanWrite(ws):
		return auth.GrantReadWrite
	case p.CanRead(ws):
		return auth.GrantRead
	}
	return "run"
}

func (a *API) listWorkspaces(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	all, err := a.Store.ListWorkspaces()
	if err != nil {
		a.writeErr(w, err)
		return
	}
	out := wire.WorkspaceList{Workspaces: []wire.Workspace{}}
	for _, ws := range all {
		if !p.CanSeeWorkspace(ws.Name) {
			continue
		}
		out.Workspaces = append(out.Workspaces, wire.Workspace{
			Name: ws.Name, ItemCount: ws.ItemCount, Access: workspaceAccess(p, ws.Name), CreatedAt: ws.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createWorkspace(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "workspace.create"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.CreateWorkspace
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if err := a.Store.CreateWorkspace(in.Name); err != nil {
		a.failed(w, r, p, action, in.Name, "", err)
		return
	}
	list, err := a.Store.ListWorkspaces()
	if err != nil {
		a.failed(w, r, p, action, in.Name, "", err)
		return
	}
	a.ok(r, p, action, in.Name, "", "")
	for _, ws := range list {
		if ws.Name == in.Name {
			writeJSON(w, http.StatusCreated, wire.Workspace{
				Name: ws.Name, ItemCount: ws.ItemCount, Access: auth.GrantReadWrite, CreatedAt: ws.CreatedAt,
			})
			return
		}
	}
	writeJSON(w, http.StatusCreated, wire.Workspace{Name: in.Name, Access: auth.GrantReadWrite})
}

func (a *API) deleteWorkspace(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "workspace.delete"
	ws := r.PathValue("ws")
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	force, err := boolParam(r, "force")
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	if err := a.Store.DeleteWorkspace(ws, force); err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	detail := ""
	if force {
		detail = "force"
	}
	a.ok(r, p, action, ws, "", detail)
	w.WriteHeader(http.StatusNoContent)
}
