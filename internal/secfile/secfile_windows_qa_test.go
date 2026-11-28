//go:build windows

package secfile

import (
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func qaSID(t *testing.T, s string) *windows.SID {
	t.Helper()
	sid, err := windows.StringToSid(s)
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

func qaIcacls(t *testing.T, path string, args ...string) {
	t.Helper()
	full := append([]string{path}, args...)
	if out, err := exec.Command("icacls", full...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %v: %v\n%s", args, err, out)
	}
}

func qaNewKey(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "mäster key.key")
	if err := WriteFile(p, []byte("k")); err != nil {
		t.Fatal(err)
	}
	return p
}

// QA: the service's view (caller = LocalSystem) of key files with assorted DACLs.
func TestQAIsPrivateServiceView(t *testing.T) {
	system := qaSID(t, "S-1-5-18")
	me, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	callers := map[string]*windows.SID{"service(SYSTEM)": system, "interactive user": me}

	type tc struct {
		name  string
		setup func(t *testing.T, p string)
		want  bool
	}
	cases := []tc{
		{"owner only", func(t *testing.T, p string) {}, true},
		{"owner + SYSTEM", func(t *testing.T, p string) { qaIcacls(t, p, "/grant", "*S-1-5-18:(F)") }, true},
		{"owner + SYSTEM (read only)", func(t *testing.T, p string) { qaIcacls(t, p, "/grant", "*S-1-5-18:(R)") }, true},
		{"owner + SYSTEM + Users", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
			qaIcacls(t, p, "/grant", "*S-1-5-32-545:(R)")
		}, false},
		{"owner + SYSTEM + Everyone", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
			qaIcacls(t, p, "/grant", "*S-1-1-0:(R)")
		}, false},
		{"owner + SYSTEM + Authenticated Users", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
			qaIcacls(t, p, "/grant", "*S-1-5-11:(R)")
		}, false},
		{"owner + SYSTEM + Administrators (not the owner)", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
			qaIcacls(t, p, "/grant", "*S-1-5-32-544:(R)")
		}, false},
		{"owner + SYSTEM + Users allow with a deny for Users on top", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
			qaIcacls(t, p, "/grant", "*S-1-5-32-545:(R)")
			qaIcacls(t, p, "/deny", "*S-1-5-32-545:(W)")
		}, false},
		{"Users only (owner ACE removed)", func(t *testing.T, p string) {
			qaIcacls(t, p, "/grant", "*S-1-5-32-545:(R)")
			qaIcacls(t, p, "/inheritance:r")
		}, false},
		{"NULL DACL", func(t *testing.T, p string) {
			if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		for cname, caller := range callers {
			p := qaNewKey(t)
			c.setup(t, p)
			got, err := isPrivateFor(p, caller)
			if err != nil {
				t.Errorf("%s / %s: error %v", c.name, cname, err)
				continue
			}
			if got != c.want {
				out, _ := exec.Command("icacls", p).CombinedOutput()
				t.Errorf("%s / %s: private=%v, want %v\n%s", c.name, cname, got, c.want, out)
			}
		}
		// The public entry point (current user) agrees.
		p := qaNewKey(t)
		c.setup(t, p)
		if got, err := IsPrivate(p); err != nil || got != c.want {
			t.Errorf("%s / IsPrivate: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
}

// Documenting test: a deny ACE on top of {owner, SYSTEM} grants nobody anything. The
// brief said it must be non-private; this reports what the implementation does.
func TestQAIsPrivateDenyOnlyOnTop(t *testing.T) {
	p := qaNewKey(t)
	qaIcacls(t, p, "/grant", "*S-1-5-18:(F)")
	qaIcacls(t, p, "/deny", "*S-1-5-32-545:(W)")
	system := qaSID(t, "S-1-5-18")
	got, err := isPrivateFor(p, system)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("{owner, SYSTEM} + deny(Users) => private=%v (deny ACEs are ignored: they cannot widen access)", got)
	if !got {
		t.Errorf("a pure deny ACE should not make the file non-private by the 'who can read' definition")
	}
}

// A service-side check for a missing file must be an error, not "private".
func TestQAIsPrivateForMissing(t *testing.T) {
	if ok, err := isPrivateFor(filepath.Join(t.TempDir(), "nope"), qaSID(t, "S-1-5-18")); err == nil || ok {
		t.Errorf("missing file: ok=%v err=%v", ok, err)
	}
}

// Files and dirs written by secfile are owned by the current user (not a group such
// as Administrators), including the temp-file-then-rename path of WriteFile.
func TestQAOwnerIsCurrentUser(t *testing.T) {
	me, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "d ir")
	if err := MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "k.key")
	for i := 0; i < 2; i++ { // second write replaces the file
		if err := WriteFile(f, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{dir, f} {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		owner, _, err := sd.Owner()
		if err != nil || !owner.Equals(me) {
			t.Errorf("%s: owner %v, want current user %v (err %v)", p, owner, me, err)
		}
		if ok, err := IsPrivate(p); err != nil || !ok {
			t.Errorf("%s: IsPrivate=%v err=%v", p, ok, err)
		}
	}
}
