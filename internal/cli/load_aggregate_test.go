package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/wire"
)

func t11BigVars(prefix string, n, size int) []wire.EnvVar {
	var vars []wire.EnvVar
	for i := 0; i < n; i++ {
		vars = append(vars, wire.EnvVar{Key: fmt.Sprintf("%s%02d", prefix, i), Value: strings.Repeat("a", size)})
	}
	return vars
}

func TestLoadAggregateBudget(t *testing.T) {
	const entry = 3 + 1 + 100000 + 1 // "K00" "=" value NUL
	env := loadEnv{lookup: t11Lookup(nil), goos: "linux", environ: []string{"HOME=/home/u", "TERM=xterm"}}

	t.Run("30 x 100 KB: the first ones that fit load, the rest are skipped naming key and budget", func(t *testing.T) {
		resp := &wire.EnvResponse{Vars: t11BigVars("K", 30, 100000)}
		script, keys, warns := buildLoadScript(shellquote.Bash, resp, "", env)
		want := (envBudget - len("HOME=/home/u") - 1 - len("TERM=xterm") - 1) / entry
		if want != 10 || len(keys) != want {
			t.Fatalf("loaded %d keys, want %d", len(keys), want)
		}
		for i, k := range keys {
			if k != fmt.Sprintf("K%02d", i) {
				t.Fatalf("keys must be added in sorted order, got %v", keys)
			}
		}
		if len(warns) != 20 {
			t.Fatalf("want 20 warnings, got %d", len(warns))
		}
		for i, w := range warns {
			k := fmt.Sprintf("K%02d", 10+i)
			if !strings.Contains(w, "skipped "+k+":") || !strings.Contains(w, "budget of 1048576 bytes") || strings.Contains(w, "aaaa") {
				t.Errorf("warning %d = %q", i, w)
			}
		}
		if strings.Contains(script, "export K10=") || !strings.Contains(script, "export K09=") {
			t.Errorf("wrong variables exported")
		}
		if !strings.Contains(script, "ENVPIN_LOADED='K00,K01,") || strings.Contains(script, "K10,") {
			t.Errorf("ENVPIN_LOADED must list only what was exported")
		}
		// everything exported plus the environment that was already there stays within the budget.
		total := len("HOME=/home/u") + 1 + len("TERM=xterm") + 1
		for _, k := range keys {
			total += len(k) + 1 + 100000 + 1
		}
		if total > envBudget {
			t.Errorf("environment would be %d bytes, over the budget %d", total, envBudget)
		}
	})

	t.Run("the current environment counts", func(t *testing.T) {
		big := loadEnv{lookup: t11Lookup(nil), goos: "linux", environ: []string{"BLOB=" + strings.Repeat("b", 500000)}}
		resp := &wire.EnvResponse{Vars: t11BigVars("K", 10, 100000)}
		_, keys, warns := buildLoadScript(shellquote.Bash, resp, "", big)
		if len(keys) != 5 || len(warns) != 5 {
			t.Errorf("keys=%d warnings=%d, want 5/5", len(keys), len(warns))
		}
	})

	t.Run("a later smaller secret that still fits is added", func(t *testing.T) {
		vars := t11BigVars("A_", 10, 100000)
		vars = append(vars, wire.EnvVar{Key: "B_HUGE", Value: strings.Repeat("a", 100000)}, wire.EnvVar{Key: "Z_SMALL", Value: "s"})
		_, keys, warns := buildLoadScript(shellquote.Bash, &wire.EnvResponse{Vars: vars}, "", env)
		if len(keys) != 11 || keys[10] != "Z_SMALL" || len(warns) != 1 || !strings.Contains(warns[0], "skipped B_HUGE:") {
			t.Errorf("keys=%v warnings=%v", keys, warns)
		}
	})

	t.Run("replacing what was loaded before does not count twice", func(t *testing.T) {
		var environ []string
		var prev []string
		for i := 0; i < 10; i++ {
			environ = append(environ, fmt.Sprintf("K%02d=%s", i, strings.Repeat("o", 100000)))
			prev = append(prev, fmt.Sprintf("K%02d", i))
		}
		e := loadEnv{lookup: t11Lookup(map[string]string{"K00": "x"}), goos: "linux", environ: environ}
		resp := &wire.EnvResponse{Vars: t11BigVars("K", 11, 100000)}
		_, keys, warns := buildLoadScript(shellquote.Bash, resp, strings.Join(prev, ","), e)
		// K00..K09 replace their old values (net zero); K10 is new and does not fit.
		if len(keys) != 10 || len(warns) != 1 || !strings.Contains(warns[0], "skipped K10:") {
			t.Errorf("keys=%d warnings=%v", len(keys), warns)
		}
	})

	t.Run("ENVPIN_SHELLVARS is not part of the environment", func(t *testing.T) {
		e := loadEnv{lookup: t11Lookup(nil), goos: "linux", environ: []string{"ENVPIN_SHELLVARS=" + strings.Repeat("N,", 50000)}}
		_, keys, _ := buildLoadScript(shellquote.Bash, &wire.EnvResponse{Vars: t11BigVars("K", 10, 100000)}, "", e)
		if len(keys) != 10 {
			t.Errorf("keys = %d, want 10", len(keys))
		}
	})

	t.Run("windows has no aggregate cap, only the per-variable limit", func(t *testing.T) {
		e := loadEnv{lookup: t11Lookup(nil), goos: "windows", environ: []string{"HOME=x"}}
		_, keys, warns := buildLoadScript(shellquote.PowerShell, &wire.EnvResponse{Vars: t11BigVars("K", 40, 30000)}, "", e) // 1.2 MB in total
		if len(keys) != 40 || len(warns) != 0 {
			t.Errorf("keys=%d warnings=%v", len(keys), warns)
		}
		_, keys, warns = buildLoadScript(shellquote.PowerShell, &wire.EnvResponse{Vars: t11BigVars("K", 2, 40000)}, "", e)
		if len(keys) != 0 || len(warns) != 2 || !strings.Contains(warns[0], "limit is 32766") {
			t.Errorf("keys=%d warnings=%v", len(keys), warns)
		}
	})
}

// BUG-8: the bash/zsh hook sends the names of all shell variables, exported or not.
func TestLoadSkipsUnexportedShellVariables(t *testing.T) {
	resp := &wire.EnvResponse{Vars: []wire.EnvVar{{Key: "MINE", Value: "from-server"}, {Key: "OTHER", Value: "o"}}}
	tests := []struct {
		name      string
		goos      string
		shellVars []string
		previous  string
		wantKeys  string
		wantWarn  int
	}{
		{"an unexported variable is kept", "linux", []string{"HOME", "MINE"}, "", "OTHER", 1},
		{"loaded by envpin before: updated", "linux", []string{"MINE", "OTHER"}, "MINE,OTHER", "MINE,OTHER", 0},
		{"none known: both load", "linux", nil, "", "MINE,OTHER", 0},
		{"case matters on linux", "linux", []string{"mine"}, "", "MINE,OTHER", 0},
		{"case-insensitive on windows", "windows", []string{"Mine"}, "", "OTHER", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := loadEnv{lookup: t11Lookup(nil), goos: tt.goos, shellVars: tt.shellVars}
			script, keys, warns := buildLoadScript(shellquote.Bash, resp, tt.previous, e)
			if strings.Join(keys, ",") != tt.wantKeys || len(warns) != tt.wantWarn {
				t.Fatalf("keys=%v warnings=%v", keys, warns)
			}
			for _, w := range warns {
				if w != "MINE is already set in this shell; not overwritten (unset it first)." || strings.Contains(w, "from-server") {
					t.Errorf("warning = %q", w)
				}
			}
			if tt.wantWarn == 1 && strings.Contains(script, "MINE=") {
				t.Errorf("MINE was exported: %q", script)
			}
		})
	}
}

func TestLoadReadsShellVariablesFromHook(t *testing.T) {
	f := &t11Env{}
	f.resp = wire.EnvResponse{Workspace: "dev", Vars: t11Vars("T11_LOCAL", "from-server", "T11_NEWVAR", "n", "T11_SECOND", "s")}
	t11Setup(t, f)
	t.Setenv(envHook, "bash")
	// newline- or comma-separated, with junk that is not a name.
	t.Setenv(envShellVars, "HOME\nT11_LOCAL,bad name,$(x)\r\nPATH")
	out, errb, err := t11Run(t, "", "load")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "T11_LOCAL") || !strings.Contains(out, "ENVPIN_LOADED='T11_NEWVAR,T11_SECOND'") {
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(errb, "Warning: T11_LOCAL is already set in this shell; not overwritten (unset it first).") ||
		!strings.Contains(errb, `Loaded 2 secrets from workspace "dev".`) {
		t.Errorf("stderr = %q", errb)
	}
}

func TestLoadHelpWarnsAboutToolVariables(t *testing.T) {
	out, _, err := t11Run(t, "", "load", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Load only secrets from workspaces you trust", "GIT_SSH_COMMAND", "loaded as-is", "1 MiB"} {
		if !strings.Contains(out, want) {
			t.Errorf("load --help lacks %q", want)
		}
	}
}
