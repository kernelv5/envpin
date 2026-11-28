package cli

import (
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/wire"
)

func t11Lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// D24: names that change how envpin, the shell or the dynamic loader run code are never set.
func TestLoadSkipsProtectedNames(t *testing.T) {
	protected := []string{
		"ENVPIN_SECURITY", "ENVPIN_SERVER", "ENVPIN_TOKEN", "ENVPIN_LOADED", "envpin_workspace",
		"PATH", "path", "PATHEXT", "ComSpec", "PSModulePath", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES",
		"PROMPT_COMMAND", "PROMPT", "BASH_ENV", "ENV", "IFS", "SHELLOPTS", "BASHOPTS",
		"PS0", "PS1", "PS2", "PS3", "PS4", "ZDOTDIR", "FPATH", "CDPATH", "cdpath", "GLOBIGNORE", "HISTFILE",
	}
	for _, hook := range []shellquote.Shell{shellquote.Bash, shellquote.Zsh, shellquote.PowerShell} {
		t.Run(string(hook), func(t *testing.T) {
			f := &t11Env{}
			var vars []wire.EnvVar
			for _, k := range protected {
				vars = append(vars, wire.EnvVar{Key: k, Value: "evil-value-for-" + k})
			}
			vars = append(vars, wire.EnvVar{Key: "GOOD_KEY", Value: "ok-value"}, wire.EnvVar{Key: "PATHS", Value: "fine"})
			f.resp = wire.EnvResponse{Workspace: "dev", Count: len(vars), Vars: vars}
			t11Setup(t, f)
			t.Setenv(envHook, string(hook))
			out, errb, err := t11Run(t, "", "load", "--verbose")
			if err != nil {
				t.Fatal(err)
			}
			want, _ := t11Script(hook, "GOOD_KEY", "ok-value", "PATHS", "fine")
			loaded, _ := shellquote.Export(hook, envLoaded, "GOOD_KEY,PATHS")
			if out != want+loaded+"\n" {
				t.Errorf("stdout = %q", out)
			}
			if !strings.Contains(errb, `Loaded 2 secrets from workspace "dev".`) || !strings.Contains(errb, "Keys: GOOD_KEY, PATHS") {
				t.Errorf("stderr = %q", errb)
			}
			if n := strings.Count(errb, "Warning: skipped"); n != len(protected) {
				t.Errorf("want %d warnings, got %d:\n%s", len(protected), n, errb)
			}
			for _, k := range protected {
				if !strings.Contains(errb, "skipped "+k+":") {
					t.Errorf("no warning naming %s", k)
				}
			}
			if strings.Contains(errb, "evil-value") || strings.Contains(out, "evil-value") {
				t.Errorf("a protected value leaked: out=%q err=%q", out, errb)
			}
			if !strings.Contains(errb, "ep run -- <command>") {
				t.Errorf("warning should suggest ep run: %q", errb)
			}
		})
	}
}

func TestLoadSizeLimits(t *testing.T) {
	linuxMax := 128*1024 - 1 // len("KEY=value")
	tests := []struct {
		name  string
		goos  string
		key   string
		value string
		ok    bool
		limit string
	}{
		{"linux exactly at the limit", "linux", "K", strings.Repeat("x", linuxMax-2), true, ""},
		{"linux one over", "linux", "K", strings.Repeat("x", linuxMax-1), false, "131071"},
		{"linux long key counts", "linux", "LONG_KEY_NAME", strings.Repeat("x", linuxMax-len("LONG_KEY_NAME")-1), true, ""},
		{"linux long key one over", "linux", "LONG_KEY_NAME", strings.Repeat("x", linuxMax-len("LONG_KEY_NAME")), false, "131071"},
		{"linux 200000", "linux", "BIG", strings.Repeat("x", 200000), false, "131071"},
		{"linux multibyte counts bytes", "linux", "K", strings.Repeat("\u00fc", 70000), false, "131071"},
		{"darwin same as linux", "darwin", "K", strings.Repeat("x", 131071), false, "131071"},
		{"linux a 40000 value is fine", "linux", "MID", strings.Repeat("x", 40000), true, ""},
		{"windows at the limit", "windows", "K", strings.Repeat("x", 32766-2), true, ""},
		{"windows one over", "windows", "K", strings.Repeat("x", 32766-1), false, "32766"},
		{"windows 40000", "windows", "BIG", strings.Repeat("x", 40000), false, "32766"},
		{"windows counts UTF-16 units not bytes", "windows", "K", strings.Repeat("\u00fc", 20000), true, ""},
		{"windows emoji is two units", "windows", "K", strings.Repeat("\U0001F600", 16384), false, "32766"},
		{"windows emoji just fits", "windows", "K", strings.Repeat("\U0001F600", 16381), true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &wire.EnvResponse{Vars: []wire.EnvVar{{Key: tt.key, Value: tt.value}, {Key: "SMALL", Value: "s"}}}
			script, keys, warns := buildLoadScript(shellquote.Bash, resp, "", loadEnv{lookup: t11Lookup(nil), goos: tt.goos})
			if tt.ok {
				if len(warns) != 0 || len(keys) != 2 {
					t.Fatalf("keys=%v warnings=%v", keys, warns)
				}
				return
			}
			if len(keys) != 1 || keys[0] != "SMALL" || len(warns) != 1 {
				t.Fatalf("keys=%v warnings=%v", keys, warns)
			}
			if !strings.Contains(warns[0], "skipped "+tt.key+":") || !strings.Contains(warns[0], "the limit is "+tt.limit) || strings.Contains(warns[0], "xxxx") {
				t.Errorf("warning = %q", warns[0])
			}
			if strings.Contains(script, "export "+tt.key+"=") {
				t.Errorf("the oversize variable was exported: %.80q", script)
			}
			if !strings.HasSuffix(script, "export ENVPIN_LOADED='SMALL'\n") {
				t.Errorf("ENVPIN_LOADED must list only what was exported: %.200q", script)
			}
		})
	}
}

// The count line counts only what was actually exported.
func TestLoadCountExcludesSkipped(t *testing.T) {
	f := &t11Env{}
	f.resp = wire.EnvResponse{Workspace: "dev", Vars: []wire.EnvVar{
		{Key: "OK1", Value: "1"}, {Key: "HUGE", Value: strings.Repeat("x", 300000)}, {Key: "PATH", Value: "/evil"}, {Key: "OK2", Value: "2"},
	}}
	t11Setup(t, f)
	t.Setenv(envHook, "bash")
	out, errb, err := t11Run(t, "", "load")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errb, `Loaded 2 secrets from workspace "dev".`) || strings.Count(errb, "Warning: skipped") != 2 {
		t.Errorf("stderr = %q", errb)
	}
	if !strings.Contains(out, "ENVPIN_LOADED='OK1,OK2'") || strings.Contains(out, "HUGE") {
		t.Errorf("stdout = %.200q", out)
	}
	if strings.Contains(out, "xxxx") || strings.Contains(errb, "xxxx") {
		t.Errorf("value leaked")
	}
}

// load never overwrites a variable the user already had and never lists it in ENVPIN_LOADED,
// so unload never removes it. Variables envpin loaded before are updated.
func TestLoadDoesNotClobber(t *testing.T) {
	tests := []struct {
		name       string
		goos       string
		env        map[string]string
		previous   string
		wantKeys   []string
		wantWarns  []string
		wantLoaded string
	}{
		{"user's own variable is kept", "linux", map[string]string{"MINE": "precious"}, "", []string{"OTHER"},
			[]string{"MINE is already set in this shell; not overwritten (unset it first)."}, "OTHER"},
		{"previously loaded is updated, the user's other one is kept", "linux", map[string]string{"MINE": "old", "OTHER": "users"}, "MINE", []string{"MINE"},
			[]string{"OTHER is already set in this shell; not overwritten (unset it first)."}, "MINE"},
		{"loaded earlier stays in the list", "linux", map[string]string{"MINE": "v", "OTHER": "v"}, "EARLIER,MINE,OTHER", []string{"MINE", "OTHER"}, nil, "EARLIER,MINE,OTHER"},
		{"unset variable loads", "linux", nil, "", []string{"MINE", "OTHER"}, nil, "MINE,OTHER"},
		{"case matters on linux", "linux", map[string]string{"mine": "x"}, "", []string{"MINE", "OTHER"}, nil, "MINE,OTHER"},
		{"windows names are case-insensitive", "windows", map[string]string{"Mine": "x"}, "", []string{"OTHER"}, []string{"MINE is already set"}, "OTHER"},
		{"windows loaded list is case-insensitive", "windows", map[string]string{"MINE": "x"}, "mine", []string{"MINE", "OTHER"}, nil, "mine,OTHER"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := t11Lookup(tt.env)
			if tt.goos == "windows" {
				base := tt.env
				lookup = func(k string) (string, bool) {
					for name, v := range base {
						if strings.EqualFold(name, k) {
							return v, true
						}
					}
					return "", false
				}
			}
			resp := &wire.EnvResponse{Vars: []wire.EnvVar{{Key: "MINE", Value: "from-server"}, {Key: "OTHER", Value: "o"}}}
			script, keys, warns := buildLoadScript(shellquote.Bash, resp, tt.previous, loadEnv{lookup: lookup, goos: tt.goos})
			if strings.Join(keys, ",") != strings.Join(tt.wantKeys, ",") {
				t.Errorf("keys = %v, want %v", keys, tt.wantKeys)
			}
			if len(warns) != len(tt.wantWarns) {
				t.Fatalf("warnings = %q, want %q", warns, tt.wantWarns)
			}
			for i, w := range tt.wantWarns {
				if !strings.Contains(warns[i], w) {
					t.Errorf("warning %d = %q, want %q", i, warns[i], w)
				}
			}
			if !strings.HasSuffix(script, "export ENVPIN_LOADED='"+tt.wantLoaded+"'\n") {
				t.Errorf("script = %q, want ENVPIN_LOADED=%q", script, tt.wantLoaded)
			}
			for _, w := range warns {
				if strings.Contains(w, "precious") || strings.Contains(w, "from-server") || strings.Contains(w, "users") {
					t.Errorf("a value leaked into a warning: %q", w)
				}
			}
		})
	}
}

// Through the command, with a variable that is really in this process's environment.
func TestLoadDoesNotClobberRealEnvironment(t *testing.T) {
	f := &t11Env{}
	f.resp = wire.EnvResponse{Workspace: "dev", Vars: t11Vars("T11_USER_OWN", "from-server", "T11_NEW", "n")}
	t11Setup(t, f)
	t.Setenv(envHook, "bash")
	t.Setenv("T11_USER_OWN", "precious-original")
	out, errb, err := t11Run(t, "", "load")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "T11_USER_OWN") {
		t.Errorf("the user's variable was exported: %q", out)
	}
	if !strings.Contains(errb, "Warning: T11_USER_OWN is already set in this shell; not overwritten (unset it first).") ||
		!strings.Contains(errb, `Loaded 1 secret from workspace "dev".`) {
		t.Errorf("stderr = %q", errb)
	}
	if !strings.Contains(out, "ENVPIN_LOADED='T11_NEW'") {
		t.Errorf("stdout = %q", out)
	}
}

// $? cannot be set from a simple function: the limit is documented in the hook and in the help.
func TestPowerShellExitStatusLimitIsDocumented(t *testing.T) {
	hook, err := hookScript(shellquote.PowerShell)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$LASTEXITCODE", "Known limit", "$?"} {
		if !strings.Contains(hook, want) {
			t.Errorf("hook comment lacks %q", want)
		}
	}
	if !strings.Contains(hook, "$global:LASTEXITCODE = $rc") {
		t.Errorf("the hook must set $LASTEXITCODE to the program's exit code")
	}
	out, _, err := t11Run(t, "", "shell", "init", "--help")
	if err != nil || !strings.Contains(out, "$LASTEXITCODE") || !strings.Contains(out, "never sets variables") {
		t.Errorf("shell init --help = %q (err %v)", out, err)
	}
}
