package api

import (
	"errors"
	"net/http"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// toWireUser never includes the password hash.
func toWireUser(u store.User) wire.User {
	g := make(map[string]string, len(u.Grants))
	for k, v := range u.Grants {
		g[k] = v
	}
	return wire.User{ID: u.ID, Name: u.Name, Role: u.Role, Grants: g, HasPassword: u.PasswordHash != "", CreatedAt: u.CreatedAt}
}

// resolveUser finds a user by ID or, failing that, by name.
func (a *API) resolveUser(idOrName string) (*store.User, error) {
	u, err := a.Store.GetUser(idOrName)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	u, err = a.Store.GetUserByName(idOrName)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("user not found")
	}
	return u, err
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !a.requireAdmin(w, r, p, "") {
		return
	}
	users, err := a.Store.ListUsers()
	if err != nil {
		a.writeErr(w, err)
		return
	}
	out := wire.UserList{Users: make([]wire.User, 0, len(users))}
	for _, u := range users {
		out.Users = append(out.Users, toWireUser(u))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "user.create"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.CreateUser
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	role := in.Role
	if role == "" {
		role = store.RoleUser
	}
	u := &store.User{Name: in.Name, Role: role, Grants: map[string]string{}}
	if in.Password != "" {
		h, err := crypto.HashPassword(in.Password)
		if err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
		u.PasswordHash = h
	}
	a.userMu.Lock()
	err := a.Store.CreateUser(u)
	a.userMu.Unlock()
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.ok(r, p, action, "", "", "user="+u.Name+" role="+u.Role)
	writeJSON(w, http.StatusCreated, toWireUser(*u))
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "user.delete"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	a.userMu.Lock()
	defer a.userMu.Unlock()
	u, err := a.resolveUser(r.PathValue("id"))
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if u.ID == p.User.ID {
		a.failed(w, r, p, action, "", "", errConflict("you cannot delete your own user"))
		return
	}
	if u.Role == store.RoleAdmin {
		all, err := a.Store.ListUsers()
		if err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
		admins := 0
		for _, o := range all {
			if o.Role == store.RoleAdmin {
				admins++
			}
		}
		if admins <= 1 {
			a.failed(w, r, p, action, "", "", errConflict("the last administrator cannot be deleted"))
			return
		}
	}
	if err := a.Store.DeleteUser(u.ID); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.Sessions.DeleteUser(u.ID)
	a.ok(r, p, action, "", "", "user="+u.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) setPassword(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "user.password"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.SetPassword
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if in.Password == "" {
		a.failed(w, r, p, action, "", "", errBad("password is required"))
		return
	}
	hash, err := crypto.HashPassword(in.Password)
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.userMu.Lock()
	defer a.userMu.Unlock()
	u, err := a.resolveUser(r.PathValue("id"))
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	u.PasswordHash = hash
	if err := a.Store.UpdateUser(u); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.Sessions.DeleteUser(u.ID) // the old password's sessions end now
	a.ok(r, p, action, "", "", "user="+u.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listGrants(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !a.requireAdmin(w, r, p, "") {
		return
	}
	u, err := a.resolveUser(r.PathValue("id"))
	if err != nil {
		a.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toWireUser(*u).Grants)
}

func (a *API) addGrant(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "grant"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.Grant
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if in.Access != store.GrantRead && in.Access != store.GrantReadWrite {
		a.failed(w, r, p, action, in.Workspace, "", errBad("access must be %q or %q", store.GrantRead, store.GrantReadWrite))
		return
	}
	exists, err := a.Store.WorkspaceExists(in.Workspace)
	if err != nil {
		a.failed(w, r, p, action, in.Workspace, "", err)
		return
	}
	if !exists {
		a.failed(w, r, p, action, in.Workspace, "", errNotFound("workspace not found"))
		return
	}
	a.userMu.Lock()
	defer a.userMu.Unlock()
	u, err := a.resolveUser(r.PathValue("id"))
	if err != nil {
		a.failed(w, r, p, action, in.Workspace, "", err)
		return
	}
	if u.Grants == nil {
		u.Grants = map[string]string{}
	}
	u.Grants[in.Workspace] = in.Access
	if err := a.Store.UpdateUser(u); err != nil {
		a.failed(w, r, p, action, in.Workspace, "", err)
		return
	}
	a.ok(r, p, action, in.Workspace, "", "user="+u.Name+" access="+in.Access)
	writeJSON(w, http.StatusOK, toWireUser(*u))
}

func (a *API) revokeGrant(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "revoke"
	ws := r.PathValue("ws")
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	a.userMu.Lock()
	defer a.userMu.Unlock()
	u, err := a.resolveUser(r.PathValue("id"))
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	if _, ok := u.Grants[ws]; !ok {
		a.failed(w, r, p, action, ws, "", errNotFound("grant not found"))
		return
	}
	delete(u.Grants, ws)
	if err := a.Store.UpdateUser(u); err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	a.ok(r, p, action, ws, "", "user="+u.Name)
	writeJSON(w, http.StatusOK, toWireUser(*u))
}
