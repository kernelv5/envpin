package api

import (
	"encoding/json"
	"testing"

	"github.com/kernelv5/envpin/internal/store"
)

// S in an expectation row means "any 2xx status".
const S = 2

type routeCase struct {
	name string
	// setup runs before every principal and returns the request to send.
	setup func(e *testEnv) (method, path string, body any)
	// want: one status per principal, in the order of `principals`.
	want [10]int
}

func static(method, path string, body any) func(*testEnv) (string, string, any) {
	return func(*testEnv) (string, string, any) { return method, path, body }
}

func TestPermissionMatrix(t *testing.T) {
	//                       admin nadmin rw   ro   narrow rotok runonly expired revoked none
	readDev := [10]int{200, 200, 200, 200, 404, 200, 403, 401, 401, 401}
	writeDev := [10]int{S, S, S, 403, 404, 403, 403, 401, 401, 401}
	adminOnly := [10]int{S, 403, 403, 403, 403, 403, 403, 401, 401, 401}
	authed := [10]int{200, 200, 200, 200, 200, 200, 200, 401, 401, 401}
	public := [10]int{200, 200, 200, 200, 200, 200, 200, 200, 200, 200}
	tokenMgr := [10]int{S, 403, S, S, 403, 403, 403, 401, 401, 401}
	sessionOnly := [10]int{403, 403, 403, 403, 403, 403, 403, 401, 401, 401}

	rmUser := func(e *testEnv, name string) {
		if u, err := e.st.GetUserByName(name); err == nil {
			_ = e.st.DeleteUser(u.ID)
		}
	}
	victim := func(e *testEnv) {
		rmUser(e, "victim")
		e.mkUser("victim", store.RoleUser, map[string]string{"dev": store.GrantRead})
	}

	cases := []routeCase{
		{"health", static("GET", "/api/v1/health", nil), public},
		{"version", static("GET", "/api/v1/version", nil), public},
		{"ping", static("GET", "/api/v1/ping", nil), authed},
		{"workspaces list", static("GET", "/api/v1/workspaces", nil), authed},
		{"workspace create", func(e *testEnv) (string, string, any) {
			_ = e.st.DeleteWorkspace("newws", true)
			return "POST", "/api/v1/workspaces", map[string]string{"name": "newws"}
		}, adminOnly},
		{"workspace delete", func(e *testEnv) (string, string, any) {
			_ = e.st.CreateWorkspace("tmpws")
			return "DELETE", "/api/v1/workspaces/tmpws", nil
		}, adminOnly},

		{"items list", static("GET", "/api/v1/workspaces/dev/items", nil), readDev},
		{"items list masked", static("GET", "/api/v1/workspaces/dev/items?mask=true", nil), readDev},
		{"item get", static("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD", nil), readDev},
		{"item reveal", static("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD?reveal=true", nil), readDev},
		{"item put", static("PUT", "/api/v1/workspaces/dev/items/MATRIX_KEY", map[string]any{"value": "matrix-value-1"}), writeDev},
		{"item delete", func(e *testEnv) (string, string, any) {
			e.put("dev", store.Item{Key: "TMP_KEY", Value: "tmp-value-123"})
			return "DELETE", "/api/v1/workspaces/dev/items/TMP_KEY", nil
		}, writeDev},
		{"versions", static("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD/versions", nil), readDev},
		{"rollback", static("POST", "/api/v1/workspaces/dev/items/DB_PASSWORD/rollback", map[string]int{"version": 1}), writeDev},
		{"item put in prod (rw has read grant only)", static("PUT", "/api/v1/workspaces/prod/items/PROD_NEW", map[string]any{"value": "x-value-1"}),
			[10]int{S, 404, 403, 404, 403, 403, 403, 401, 401, 401}},

		{"env load json", static("POST", "/api/v1/env", map[string]any{"workspace": "dev", "shell": "json"}), readDev},
		{"env load bash", static("POST", "/api/v1/env", map[string]any{"workspace": "dev", "shell": "bash"}), readDev},
		{"env run json", static("POST", "/api/v1/env", map[string]any{"workspace": "dev", "shell": "json", "purpose": "run"}),
			[10]int{200, 200, 200, 200, 404, 200, 200, 401, 401, 401}},
		{"env run bash", static("POST", "/api/v1/env", map[string]any{"workspace": "dev", "shell": "bash", "purpose": "run"}),
			[10]int{200, 200, 200, 200, 404, 200, 403, 401, 401, 401}},

		{"users list", static("GET", "/api/v1/users", nil), adminOnly},
		{"user create", func(e *testEnv) (string, string, any) {
			rmUser(e, "newuser")
			return "POST", "/api/v1/users", map[string]string{"name": "newuser"}
		}, adminOnly},
		{"user delete", func(e *testEnv) (string, string, any) {
			victim(e)
			return "DELETE", "/api/v1/users/victim", nil
		}, [10]int{204, 403, 403, 403, 403, 403, 403, 401, 401, 401}},
		{"user password", func(e *testEnv) (string, string, any) {
			victim(e)
			return "POST", "/api/v1/users/victim/password", map[string]string{"password": "new-password-123"}
		}, [10]int{204, 403, 403, 403, 403, 403, 403, 401, 401, 401}},
		{"grants list", func(e *testEnv) (string, string, any) {
			victim(e)
			return "GET", "/api/v1/users/victim/grants", nil
		}, adminOnly},
		{"grant add", func(e *testEnv) (string, string, any) {
			victim(e)
			return "POST", "/api/v1/users/victim/grants", map[string]string{"workspace": "prod", "access": "read"}
		}, adminOnly},
		{"grant revoke", func(e *testEnv) (string, string, any) {
			victim(e)
			return "DELETE", "/api/v1/users/victim/grants/dev", nil
		}, adminOnly},

		{"tokens list", static("GET", "/api/v1/tokens", nil), tokenMgr},
		{"token create", static("POST", "/api/v1/tokens", map[string]any{"label": "matrix"}), tokenMgr},
		{"token revoke own", func(e *testEnv) (string, string, any) {
			_, tk := e.mkToken(e.users["rw"], store.Token{Label: "to-revoke"})
			return "DELETE", "/api/v1/tokens/" + tk.ID, nil
		}, [10]int{204, 403, 204, 403, 403, 403, 403, 401, 401, 401}},

		{"settings get", static("GET", "/api/v1/settings", nil), adminOnly},
		{"settings put", static("PUT", "/api/v1/settings", map[string]string{"clipboard_clear": "30s"}), adminOnly},
		{"server info", static("GET", "/api/v1/server", nil), adminOnly},

		{"auth session with token", static("GET", "/api/v1/auth/session", nil), sessionOnly},
		{"auth logout with token", static("POST", "/api/v1/auth/logout", nil), sessionOnly},
	}

	e := newTestEnv(t)
	for _, tc := range cases {
		for i, who := range principals {
			want := tc.want[i]
			method, path, body := tc.setup(e)
			w := e.as(who, method, path, body)
			ok := w.Code == want || (want == S && w.Code/100 == 2)
			if !ok {
				t.Errorf("%s as %s: %s %s = %d, want %d; body: %s", tc.name, who, method, path, w.Code, want, w.Body.String())
			}
			if w.Code >= 400 {
				var eb struct {
					Error struct{ Code, Message string } `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &eb); err != nil || eb.Error.Code == "" || eb.Error.Message == "" {
					t.Errorf("%s as %s: error response is not the standard body: %q", tc.name, who, w.Body.String())
				}
			}
			if w.Header().Get("X-Envpin-Version") == "" {
				t.Errorf("%s as %s: missing X-Envpin-Version header", tc.name, who)
			}
		}
	}
	e.secrets = append(e.secrets, "matrix-value-1", "x-value-1", "tmp-value-123")
	e.assertNoValuesInAudit()
}
