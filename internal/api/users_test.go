package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

func TestUserCreateListDelete(t *testing.T) {
	e := newTestEnv(t)
	w := e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "alice", "password": "alice-pass-123"})
	wantStatus(t, w, 201)
	u := decode[wire.User](t, w)
	if u.Name != "alice" || u.Role != "user" || !u.HasPassword || u.ID == "" || u.Grants == nil {
		t.Fatalf("created = %+v", u)
	}
	// Token-only user (agent): no password.
	if a := decode[wire.User](t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "ai-agent"})); a.HasPassword {
		t.Fatalf("agent has password: %+v", a)
	}
	if a2 := decode[wire.User](t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "boss", "role": "admin"})); a2.Role != "admin" {
		t.Fatalf("role = %q", a2.Role)
	}
	wantError(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "alice"}), 409, "conflict")
	wantError(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "Bad Name"}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "zed", "role": "root"}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/users", `{"name":"zed","hash":"x"}`), 400, "bad_request")

	lw := e.as("admin", "GET", "/api/v1/users", nil)
	wantStatus(t, lw, 200)
	// Password hashes never leave the server, under any name.
	for _, bad := range []string{"argon2id", "password_hash", "PasswordHash", "alice-pass-123"} {
		if strings.Contains(lw.Body.String(), bad) || strings.Contains(w.Body.String(), bad) {
			t.Fatalf("response contains %q", bad)
		}
	}
	list := decode[wire.UserList](t, lw)
	names := []string{}
	for _, u := range list.Users {
		names = append(names, u.Name)
	}
	if strings.Join(names, ",") != "admin,ai-agent,alice,boss,ro,rw" {
		t.Fatalf("users = %v", names)
	}

	// Delete by name and by ID; tokens go with the user.
	_, tk := e.mkToken(e.users["ro"], store.Token{Label: "ro-extra"})
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/users/alice", nil), 204)
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/users/"+u.ID, nil), 404)
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/users/"+e.users["ro"].ID, nil), 204)
	if _, err := e.st.GetToken(tk.ID); err == nil {
		t.Fatal("token of deleted user still exists")
	}
	wantError(t, e.as("ro", "GET", "/api/v1/ping", nil), 401, "unauthorized")
}

func TestUserDeleteGuards(t *testing.T) {
	e := newTestEnv(t)
	// Self-deletion (by name or ID) is refused.
	wantError(t, e.as("admin", "DELETE", "/api/v1/users/admin", nil), 409, "conflict")
	wantError(t, e.as("admin", "DELETE", "/api/v1/users/"+e.users["admin"].ID, nil), 409, "conflict")
	wantError(t, e.as("admin", "DELETE", "/api/v1/users/ghost", nil), 404, "not_found")

	// With a second admin, either admin can delete the other, never themself.
	second := e.mkUser("admin2", store.RoleAdmin, map[string]string{})
	tok, _ := e.mkToken(second, store.Token{Label: "a2"})
	wantError(t, e.do(tok, "DELETE", "/api/v1/users/admin2", nil), 409, "conflict")
	wantStatus(t, e.do(tok, "DELETE", "/api/v1/users/admin", nil), 204)
	// admin2 is now the last admin and cannot be removed (no other admin can ask for it).
	wantError(t, e.do(tok, "DELETE", "/api/v1/users/admin2", nil), 409, "conflict")
}

func TestUserGrants(t *testing.T) {
	e := newTestEnv(t)
	e.mkUser("carol", store.RoleUser, map[string]string{})
	ctok := func() string { // a fresh token for carol each time, as admin would hand out
		tok, _ := e.mkToken(e.users["carol"], store.Token{Label: "c"})
		return tok
	}
	wantError(t, e.do(ctok(), "GET", "/api/v1/workspaces/dev/items", nil), 404, "not_found")

	w := e.as("admin", "POST", "/api/v1/users/carol/grants", map[string]string{"workspace": "dev", "access": "read"})
	wantStatus(t, w, 200)
	if u := decode[wire.User](t, w); u.Grants["dev"] != "read" {
		t.Fatalf("grants = %+v", u.Grants)
	}
	wantStatus(t, e.do(ctok(), "GET", "/api/v1/workspaces/dev/items", nil), 200)
	wantError(t, e.do(ctok(), "PUT", "/api/v1/workspaces/dev/items/C_KEY", map[string]string{"value": "carol-value-1"}), 403, "forbidden")

	// Upgrade to read-write, address the user by ID.
	wantStatus(t, e.as("admin", "POST", "/api/v1/users/"+e.users["carol"].ID+"/grants", map[string]string{"workspace": "dev", "access": "read-write"}), 200)
	wantStatus(t, e.do(ctok(), "PUT", "/api/v1/workspaces/dev/items/C_KEY", map[string]string{"value": "carol-value-1"}), 201)

	grants := decode[map[string]string](t, e.as("admin", "GET", "/api/v1/users/carol/grants", nil))
	if len(grants) != 1 || grants["dev"] != "read-write" {
		t.Fatalf("grants list = %v", grants)
	}

	wantError(t, e.as("admin", "POST", "/api/v1/users/carol/grants", map[string]string{"workspace": "nope", "access": "read"}), 404, "not_found")
	wantError(t, e.as("admin", "POST", "/api/v1/users/carol/grants", map[string]string{"workspace": "dev", "access": "write"}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/users/carol/grants", map[string]string{"workspace": "dev"}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/users/ghost/grants", map[string]string{"workspace": "dev", "access": "read"}), 404, "not_found")
	wantError(t, e.as("admin", "GET", "/api/v1/users/ghost/grants", nil), 404, "not_found")

	rv := e.as("admin", "DELETE", "/api/v1/users/carol/grants/dev", nil)
	wantStatus(t, rv, 200)
	if u := decode[wire.User](t, rv); len(u.Grants) != 0 {
		t.Fatalf("grants after revoke = %+v", u.Grants)
	}
	wantError(t, e.as("admin", "DELETE", "/api/v1/users/carol/grants/dev", nil), 404, "not_found")
	wantError(t, e.do(ctok(), "GET", "/api/v1/workspaces/dev/items", nil), 404, "not_found")

	evs := e.auditEvents(store.AuditFilter{})
	if hasEvent(evs, "grant", "ok") == nil || hasEvent(evs, "revoke", "ok") == nil {
		t.Fatalf("grant/revoke not audited: %+v", evs)
	}
}

func TestPasswordResetEndsSessions(t *testing.T) {
	e := newTestEnv(t)
	wantStatus(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "dave", "password": "dave-old-pass-1"}), 201)

	login := func(pw string) *http.Cookie {
		w := e.doWith("POST", "/api/v1/auth/login", map[string]string{"username": "dave", "password": pw}, nil)
		if w.Code != 200 {
			return nil
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == "envpin_session" {
				return c
			}
		}
		return nil
	}
	cookie := login("dave-old-pass-1")
	if cookie == nil {
		t.Fatal("login failed")
	}
	session := func() int {
		return e.doWith("GET", "/api/v1/auth/session", nil, func(r *http.Request) { r.AddCookie(cookie) }).Code
	}
	if session() != 200 {
		t.Fatal("session should be valid")
	}
	wantError(t, e.as("admin", "POST", "/api/v1/users/dave/password", map[string]string{"password": ""}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/users/ghost/password", map[string]string{"password": "whatever-123"}), 404, "not_found")
	wantStatus(t, e.as("admin", "POST", "/api/v1/users/dave/password", map[string]string{"password": "dave-new-pass-2"}), 204)
	if session() != 401 {
		t.Fatal("password reset must end the user's sessions")
	}
	if login("dave-old-pass-1") != nil {
		t.Fatal("old password still works")
	}
	if login("dave-new-pass-2") == nil {
		t.Fatal("new password does not work")
	}
	// Deleting the user ends sessions too.
	cookie = login("dave-new-pass-2")
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/users/dave", nil), 204)
	if session() != 401 {
		t.Fatal("session survives user deletion")
	}
}
