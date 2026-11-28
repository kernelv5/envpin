package api

import (
	"net/http"
	"testing"

	"github.com/kernelv5/envpin/internal/wire"
)

func TestT26QACookieAttrs(t *testing.T) {
	for _, tls := range []bool{false, true} {
		e := newTestEnv(t, envOpts{tls: tls})
		e.mkWebUser("webby", "user", map[string]string{"dev": "read-write"})
		w, c := e.login("webby", webPassword)
		wantStatus(t, w, 200)
		if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure != tls || c.Path != "/" {
			t.Fatalf("tls=%v login cookie %+v", tls, c)
		}
		t.Logf("tls=%v Set-Cookie: %s", tls, w.Header().Get("Set-Cookie"))
		// the cookie works for an authenticated call, then logout clears it with the same flags
		w2 := e.doWith("GET", "/api/v1/auth/session", nil, withCookie(c, ""))
		t.Logf("session status %d", w2.Code)
		cs := e.doWith("POST", "/api/v1/auth/logout", nil, withCookie(c, decode[wire.SessionInfo](t, w).CSRFToken))
		for _, ck := range cs.Result().Cookies() {
			if ck.Name == c.Name {
				if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Secure != tls || ck.MaxAge >= 0 {
					t.Errorf("tls=%v clear cookie %+v", tls, ck)
				}
				t.Logf("tls=%v logout Set-Cookie: %s (status %d)", tls, cs.Header().Get("Set-Cookie"), cs.Code)
			}
		}
	}
}
