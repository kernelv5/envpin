// Package service installs envpin as an operating-system service: a systemd
// unit on Linux, a launchd agent on macOS and a Windows service. The unit text
// generators here are platform independent (and unit-tested everywhere); the
// install_<os>.go files do the actual writing.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/kernelv5/envpin/internal/config"
	"gopkg.in/yaml.v3"
)

// Service identity.
const (
	Name         = "envpin"            // systemd unit / Windows service name
	DisplayName  = "ep secrets server" // Windows display name
	Description  = "envpin self-hosted secrets server (encrypted store, REST API, web UI, MCP endpoint)"
	LaunchdLabel = "dev.envpin.server"
)

// Options is the input of Install.
type Options struct {
	Cfg    *config.Server // loaded server configuration (Cfg.Path is the config file)
	Exe    string         // path of the envpin binary; "" = the running binary
	System bool           // Linux only: install a system-wide unit instead of a user unit
	DryRun bool           // print what would be done, change nothing
	Out    io.Writer      // report (stdout)
	Err    io.Writer      // warnings (stderr)
}

// Plan is the resolved, absolute description of what the service runs.
type Plan struct {
	Exe        string   // absolute path of the binary
	ConfigPath string   // absolute config file path
	DataDir    string   // absolute data directory
	KeyFile    string   // absolute key file (only used in keyfile mode)
	ExtraArgs  []string // additional flags after --config (--data-dir/--key-file, see Prepare)
	UnlockMode string
	Notes      []string // extra notes to show the user
}

// Args is the argument vector after the binary: server --config <path> [extra flags].
func (p *Plan) Args() []string {
	args := []string{"server", "--config", p.ConfigPath}
	return append(args, p.ExtraArgs...)
}

// executable is replaced in tests.
var executable = os.Executable

// resolveExe returns the absolute, symlink-free path of the running binary.
func resolveExe() (string, error) {
	exe, err := executable()
	if err != nil {
		return "", fmt.Errorf("cannot determine the path of the envpin binary: %w", err)
	}
	if r, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = r
	}
	return filepath.Abs(exe)
}

// envOverrides are server settings that can come from the environment. Only the
// two path settings are carried into the service (as flags); the others are not.
var envPathData, envPathKey = "ENVPIN_STORAGE_DATA_DIR", "ENVPIN_UNLOCK_KEY_FILE"

var envSettingPrefixes = []string{
	"ENVPIN_LISTEN_", "ENVPIN_TLS_", "ENVPIN_STORAGE_", "ENVPIN_UNLOCK_",
	"ENVPIN_SESSION_", "ENVPIN_AUDIT_", "ENVPIN_MCP_",
}

func checkPath(label, p string) error {
	if p == "" {
		return fmt.Errorf("%s is empty", label)
	}
	for _, r := range p {
		if r < ' ' || r == 0x7f {
			return fmt.Errorf("%s contains a control character; cannot be installed as a service path", label)
		}
	}
	return nil
}

// rawFilePaths returns storage.data_dir and unlock.key_file exactly as written in
// the config file ("" if the key is absent); exists is false if there is no file.
func rawFilePaths(path string) (dataDir, keyFile string, exists bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	var doc struct {
		Storage struct {
			DataDir string `yaml:"data_dir"`
		} `yaml:"storage"`
		Unlock struct {
			KeyFile string `yaml:"key_file"`
		} `yaml:"unlock"`
	}
	if yaml.Unmarshal(b, &doc) != nil {
		return "", "", true
	}
	return doc.Storage.DataDir, doc.Unlock.KeyFile, true
}

func needsAbsFlag(raw, envName string) bool {
	if v, ok := os.LookupEnv(envName); ok && v != "" {
		return true // the service will not see this env var: pin the value
	}
	return raw == "" || !filepath.IsAbs(raw)
}

// Prepare resolves the absolute paths the service will use.
//
// The service always runs `<exe> server --config <abs path>`. When the config file
// does not set storage.data_dir / unlock.key_file to an absolute path (they come
// from defaults, "~" or a relative path, which a service running as another
// account or in another directory would resolve differently), or when the value
// came from an environment variable, the resolved absolute path is also passed as
// --data-dir / --key-file. The user's config file is never rewritten.
func Prepare(o Options) (*Plan, error) {
	if o.Cfg == nil {
		return nil, errors.New("service: no server configuration")
	}
	exe := o.Exe
	var err error
	if exe == "" {
		if exe, err = resolveExe(); err != nil {
			return nil, err
		}
	}
	cfgPath, err := filepath.Abs(o.Cfg.Path)
	if err != nil {
		return nil, err
	}
	dataDir, err := filepath.Abs(o.Cfg.Storage.DataDir)
	if err != nil {
		return nil, err
	}
	keyFile, err := filepath.Abs(o.Cfg.Unlock.KeyFile)
	if err != nil {
		return nil, err
	}
	p := &Plan{Exe: exe, ConfigPath: cfgPath, DataDir: dataDir, KeyFile: keyFile, UnlockMode: o.Cfg.Unlock.Mode}
	for label, v := range map[string]string{"binary path": p.Exe, "config path": p.ConfigPath, "data directory": p.DataDir, "key file": p.KeyFile} {
		if err := checkPath(label, v); err != nil {
			return nil, err
		}
	}

	rawData, rawKey, exists := rawFilePaths(cfgPath)
	if !exists {
		// The config file is about to be created (or, in a dry run, would be) with the
		// absolute default paths of this user written into it.
		rawData, rawKey = p.DataDir, p.KeyFile
	}
	if needsAbsFlag(rawData, envPathData) {
		p.ExtraArgs = append(p.ExtraArgs, "--data-dir", p.DataDir)
	}
	if p.UnlockMode == config.UnlockKeyfile && needsAbsFlag(rawKey, envPathKey) {
		p.ExtraArgs = append(p.ExtraArgs, "--key-file", p.KeyFile)
	}
	if len(p.ExtraArgs) > 0 {
		p.Notes = append(p.Notes, "The config file does not give absolute data_dir/key_file paths (or they came from the environment), so they are passed to the service as --data-dir/--key-file. The config file itself is not modified.")
	}

	var ignored []string
	for _, kv := range os.Environ() {
		name, val, _ := strings.Cut(kv, "=")
		if val == "" || name == envPathData || name == envPathKey {
			continue
		}
		for _, pre := range envSettingPrefixes {
			if strings.HasPrefix(name, pre) {
				ignored = append(ignored, name)
				break
			}
		}
	}
	if len(ignored) > 0 {
		p.Notes = append(p.Notes, "These environment variables apply in this shell but will NOT reach the service: "+strings.Join(ignored, ", ")+". Put the settings in the config file instead.")
	}
	return p, nil
}

// Install prints the plan and installs the service for the current OS.
func Install(o Options) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	p, err := Prepare(o)
	if err != nil {
		return err
	}
	printPlan(o, p)
	return install(o, p)
}

// printPlan prints what the registration will run and where its files are.
func printPlan(o Options, p *Plan) {
	if o.DryRun {
		fmt.Fprintln(o.Out, "Dry run: nothing is written or changed.")
		fmt.Fprintln(o.Out)
	}
	fmt.Fprintf(o.Out, "Binary:      %s\n", p.Exe)
	fmt.Fprintf(o.Out, "Config:      %s\n", p.ConfigPath)
	fmt.Fprintf(o.Out, "Data dir:    %s\n", p.DataDir)
	fmt.Fprintf(o.Out, "Unlock mode: %s\n", p.UnlockMode)
	for _, n := range p.Notes {
		fmt.Fprintf(o.Out, "Note: %s\n", n)
	}
	if p.UnlockMode == config.UnlockPassword {
		fmt.Fprintf(o.Err, "warning: unlock.mode is \"password\". A service cannot prompt for the master password, so it can only start if ENVPIN_MASTER_PASSWORD is provided to it by the service manager. %s\n         Alternatively switch to a key file first: ep server rekey --to keyfile\n", passwordHint(p))
	}
	fmt.Fprintln(o.Out)
}

// ---------------------------------------------------------------------------
// systemd

// systemdQuote quotes s as one word of a systemd command line (ExecStart=) or,
// with exec=false, of a path list such as ReadWritePaths=. '%' is doubled (systemd
// specifiers) and, in command lines, '$' too (variable substitution).
func systemdQuote(s string, exec bool) string {
	if s == "" {
		return `""`
	}
	s = strings.ReplaceAll(s, "%", "%%")
	if exec {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	need := false
	for _, r := range s {
		if r <= ' ' || r == 0x7f || strings.ContainsRune(`"'\;`, r) {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// RenderSystemdUnit renders the unit file. For a system unit, user is the account
// the service runs as.
func RenderSystemdUnit(p *Plan, system bool, user string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	words := []string{systemdQuote(p.Exe, true)}
	for _, a := range p.Args() {
		words = append(words, systemdQuote(a, true))
	}
	w("[Unit]\n")
	w("Description=ep secrets server\n")
	w("Documentation=https://github.com/kernelv5/envpin\n")
	if system {
		w("After=network-online.target\n")
		w("Wants=network-online.target\n")
	}
	w("\n[Service]\n")
	w("Type=simple\n")
	w("ExecStart=%s\n", strings.Join(words, " "))
	w("Restart=on-failure\n")
	w("RestartSec=5\n")
	if system {
		w("User=%s\n", user)
	}
	w("NoNewPrivileges=true\n")
	w("PrivateTmp=true\n")
	if system {
		rw := []string{systemdQuote(p.DataDir, false)}
		if d := path.Dir(p.ConfigPath); d != p.DataDir {
			rw = append(rw, systemdQuote(d, false))
		}
		w("ProtectSystem=strict\n")
		w("ProtectHome=read-only\n")
		w("ReadWritePaths=%s\n", strings.Join(rw, " "))
	}
	if p.UnlockMode == config.UnlockPassword {
		w("# Password unlock: provide ENVPIN_MASTER_PASSWORD from a file only you can read (chmod 600), e.g.\n")
		w("#EnvironmentFile=/path/to/envpin-master.env\n")
	}
	w("\n[Install]\n")
	if system {
		w("WantedBy=multi-user.target\n")
	} else {
		w("WantedBy=default.target\n")
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// launchd

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// LaunchdLogDir is where the launchd agent's stdout/stderr go.
func LaunchdLogDir(home string) string { return path.Join(home, "Library", "Logs", "envpin") }

// LaunchdPlistPath is the agent plist location.
func LaunchdPlistPath(home string) string {
	return path.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist")
}

// RenderLaunchdPlist renders the launchd agent property list.
func RenderLaunchdPlist(p *Plan, home string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	logs := LaunchdLogDir(home)
	w("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	w("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	w("<plist version=\"1.0\">\n<dict>\n")
	w("\t<key>Label</key>\n\t<string>%s</string>\n", xmlEscape(LaunchdLabel))
	w("\t<key>ProgramArguments</key>\n\t<array>\n")
	w("\t\t<string>%s</string>\n", xmlEscape(p.Exe))
	for _, a := range p.Args() {
		w("\t\t<string>%s</string>\n", xmlEscape(a))
	}
	w("\t</array>\n")
	w("\t<key>RunAtLoad</key>\n\t<true/>\n")
	w("\t<key>KeepAlive</key>\n\t<true/>\n")
	w("\t<key>StandardOutPath</key>\n\t<string>%s</string>\n", xmlEscape(path.Join(logs, "envpin.out.log")))
	w("\t<key>StandardErrorPath</key>\n\t<string>%s</string>\n", xmlEscape(path.Join(logs, "envpin.err.log")))
	w("</dict>\n</plist>\n")
	return b.String()
}

// ---------------------------------------------------------------------------
// Windows

// escapeWinArg quotes one argument the way CommandLineToArgvW / the Go runtime
// expect (identical to syscall.EscapeArg, which golang.org/x/sys/windows/svc/mgr
// uses to build the service's binary path).
func escapeWinArg(s string) string {
	if s == "" {
		return `""`
	}
	needsBackslash, hasSpace := false, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\\':
			needsBackslash = true
		case ' ', '\t':
			hasSpace = true
		}
	}
	if !needsBackslash && !hasSpace {
		return s
	}
	if !needsBackslash {
		return `"` + s + `"`
	}
	var b strings.Builder
	if hasSpace {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		default:
			slashes = 0
		case '\\':
			slashes++
		case '"':
			for ; slashes > 0; slashes-- {
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	if hasSpace {
		for ; slashes > 0; slashes-- {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
	}
	return b.String()
}

// WindowsCommandLine is the service's binary path with arguments, quoted exactly as
// svc/mgr registers it (paths with spaces end up in double quotes).
func WindowsCommandLine(exe string, args []string) string {
	parts := []string{escapeWinArg(exe)}
	for _, a := range args {
		parts = append(parts, escapeWinArg(a))
	}
	return strings.Join(parts, " ")
}
