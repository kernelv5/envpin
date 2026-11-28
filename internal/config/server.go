package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

type Listen struct {
	Address      string   `yaml:"address"`
	Port         int      `yaml:"port"`
	AllowedCIDRs []string `yaml:"allowed_cidrs"`
}

type TLS struct {
	Enabled  bool   `yaml:"enabled"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

type Storage struct {
	DataDir string `yaml:"data_dir"`
}

type Unlock struct {
	Mode    string `yaml:"mode"` // "keyfile" | "password"
	KeyFile string `yaml:"key_file"`
}

type Session struct {
	UIIdleTimeout   Duration `yaml:"ui_idle_timeout"`
	DefaultTokenTTL Duration `yaml:"default_token_ttl"`
}

type Audit struct {
	RetentionDays int `yaml:"retention_days"`
}

type MCP struct {
	Enabled      bool     `yaml:"enabled"`
	AllowRun     bool     `yaml:"allow_run"`
	RunAllowlist []string `yaml:"run_allowlist"`
}

// Server is the server configuration (SPEC 11).
type Server struct {
	Listen  Listen  `yaml:"listen"`
	TLS     TLS     `yaml:"tls"`
	Storage Storage `yaml:"storage"`
	Unlock  Unlock  `yaml:"unlock"`
	Session Session `yaml:"session"`
	Audit   Audit   `yaml:"audit"`
	MCP     MCP     `yaml:"mcp"`
	Path    string  `yaml:"-"` // file it was loaded from
}

// Unlock modes.
const (
	UnlockKeyfile  = "keyfile"
	UnlockPassword = "password"
)

// ErrTLSRequired is returned (wrapped) by Validate when the server would listen
// beyond loopback without TLS.
var ErrTLSRequired = errors.New("TLS required when not bound to loopback")

type tlsRequiredError struct{ msg string }

func (e *tlsRequiredError) Error() string { return e.msg }
func (e *tlsRequiredError) Unwrap() error { return ErrTLSRequired }

// DefaultServer returns the SPEC 11 defaults.
func DefaultServer() Server {
	base := BaseDir()
	return Server{
		Listen:  Listen{Address: "127.0.0.1", Port: 7700, AllowedCIDRs: []string{}},
		Storage: Storage{DataDir: filepath.Join(base, "data")},
		Unlock:  Unlock{Mode: UnlockKeyfile, KeyFile: filepath.Join(base, "master.key")},
		Session: Session{UIIdleTimeout: Duration(15 * time.Minute)},
		Audit:   Audit{RetentionDays: 90},
		MCP:     MCP{Enabled: true, RunAllowlist: []string{}},
	}
}

// IsLoopback reports whether address is 127.0.0.0/8, ::1 or "localhost".
func IsLoopback(address string) bool {
	a := strings.TrimSpace(address)
	a = strings.TrimSuffix(strings.TrimPrefix(a, "["), "]")
	if strings.EqualFold(a, "localhost") {
		return true
	}
	ip := net.ParseIP(a)
	return ip != nil && ip.IsLoopback()
}

// normalizeAddress trims whitespace and one pair of surrounding brackets ("[::1]" -> "::1").
func normalizeAddress(a string) string {
	a = strings.TrimSpace(a)
	if len(a) >= 2 && a[0] == '[' && a[len(a)-1] == ']' {
		a = strings.TrimSpace(a[1 : len(a)-1])
	}
	return a
}

// Addr returns host:port for net.Listen.
func (s *Server) Addr() string {
	return net.JoinHostPort(normalizeAddress(s.Listen.Address), strconv.Itoa(s.Listen.Port))
}

// ParsedCIDRs returns the parsed allowed_cidrs (invalid entries are skipped; Validate rejects them).
func (s *Server) ParsedCIDRs() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range s.Listen.AllowedCIDRs {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// Validate checks the configuration for consistency.
func (s *Server) Validate() error {
	if s.Listen.Port < 1 || s.Listen.Port > 65535 {
		return fmt.Errorf("listen.port %d out of range (1-65535)", s.Listen.Port)
	}
	addr := normalizeAddress(s.Listen.Address)
	if addr == "" {
		return errors.New("listen.address must not be empty")
	}
	if !strings.EqualFold(addr, "localhost") && net.ParseIP(addr) == nil {
		return fmt.Errorf("listen.address %q must be an IP address or \"localhost\"", s.Listen.Address)
	}
	for _, c := range s.Listen.AllowedCIDRs {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(c)); err != nil {
			return fmt.Errorf("listen.allowed_cidrs: %q is not a valid CIDR (example: 10.0.0.0/8)", c)
		}
	}
	if strings.TrimSpace(s.Storage.DataDir) == "" {
		return errors.New("storage.data_dir must not be empty")
	}
	switch s.Unlock.Mode {
	case UnlockKeyfile:
		if strings.TrimSpace(s.Unlock.KeyFile) == "" {
			return errors.New("unlock.key_file is required when unlock.mode is keyfile")
		}
	case UnlockPassword:
	default:
		return fmt.Errorf("unlock.mode %q is invalid (use keyfile or password)", s.Unlock.Mode)
	}
	if s.Audit.RetentionDays < 1 {
		return fmt.Errorf("audit.retention_days %d must be at least 1", s.Audit.RetentionDays)
	}
	if s.Session.UIIdleTimeout < 0 {
		return errors.New("session.ui_idle_timeout must not be negative")
	}
	if s.Session.DefaultTokenTTL < 0 {
		return errors.New("session.default_token_ttl must not be negative")
	}
	if (s.TLS.CertFile == "") != (s.TLS.KeyFile == "") {
		return errors.New("tls.cert_file and tls.key_file must be set together (or both left empty to auto-generate)")
	}
	if !IsLoopback(addr) && !s.TLS.Enabled {
		return &tlsRequiredError{msg: fmt.Sprintf("refusing to listen on %s: TLS is required when not bound to loopback (set tls.enabled: true; leave cert_file empty to auto-generate a self-signed certificate)", addr)}
	}
	return nil
}

func (s *Server) expandPaths() {
	s.Listen.Address = normalizeAddress(s.Listen.Address)
	s.Storage.DataDir = ExpandHome(s.Storage.DataDir)
	s.Unlock.KeyFile = ExpandHome(s.Unlock.KeyFile)
	s.TLS.CertFile = ExpandHome(s.TLS.CertFile)
	s.TLS.KeyFile = ExpandHome(s.TLS.KeyFile)
}

// setting describes one configurable value: its env var, its flag, and how to apply a raw string.
type setting struct {
	env, flag string
	apply     func(s *Server, raw string) error
}

func parseBool(raw string) (bool, error) {
	b, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, errors.New("expected true or false")
	}
	return b, nil
}

func parseInt(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, errors.New("expected a whole number")
	}
	return n, nil
}

// splitList splits a comma-separated list, dropping blanks. Never returns nil.
func splitList(raw string) []string {
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func strSetting(env, flag string, f func(s *Server) *string) setting {
	return setting{env, flag, func(s *Server, raw string) error { *f(s) = raw; return nil }}
}

func boolSetting(env, flag string, f func(s *Server) *bool) setting {
	return setting{env, flag, func(s *Server, raw string) error {
		b, err := parseBool(raw)
		if err != nil {
			return err
		}
		*f(s) = b
		return nil
	}}
}

func durSetting(env, flag string, f func(s *Server) *Duration) setting {
	return setting{env, flag, func(s *Server, raw string) error {
		d, err := ParseDuration(raw)
		if err != nil {
			return err
		}
		*f(s) = d
		return nil
	}}
}

func listSetting(env, flag string, f func(s *Server) *[]string) setting {
	return setting{env, flag, func(s *Server, raw string) error { *f(s) = splitList(raw); return nil }}
}

var settings = []setting{
	strSetting("ENVPIN_LISTEN_ADDRESS", "address", func(s *Server) *string { return &s.Listen.Address }),
	{"ENVPIN_LISTEN_PORT", "port", func(s *Server, raw string) error {
		n, err := parseInt(raw)
		if err != nil {
			return err
		}
		s.Listen.Port = n
		return nil
	}},
	listSetting("ENVPIN_LISTEN_ALLOWED_CIDRS", "allowed-cidrs", func(s *Server) *[]string { return &s.Listen.AllowedCIDRs }),
	boolSetting("ENVPIN_TLS_ENABLED", "tls", func(s *Server) *bool { return &s.TLS.Enabled }),
	strSetting("ENVPIN_TLS_CERT_FILE", "tls-cert", func(s *Server) *string { return &s.TLS.CertFile }),
	strSetting("ENVPIN_TLS_KEY_FILE", "tls-key", func(s *Server) *string { return &s.TLS.KeyFile }),
	strSetting("ENVPIN_STORAGE_DATA_DIR", "data-dir", func(s *Server) *string { return &s.Storage.DataDir }),
	strSetting("ENVPIN_UNLOCK_MODE", "unlock-mode", func(s *Server) *string { return &s.Unlock.Mode }),
	strSetting("ENVPIN_UNLOCK_KEY_FILE", "key-file", func(s *Server) *string { return &s.Unlock.KeyFile }),
	durSetting("ENVPIN_SESSION_UI_IDLE_TIMEOUT", "ui-idle-timeout", func(s *Server) *Duration { return &s.Session.UIIdleTimeout }),
	durSetting("ENVPIN_SESSION_DEFAULT_TOKEN_TTL", "default-token-ttl", func(s *Server) *Duration { return &s.Session.DefaultTokenTTL }),
	{"ENVPIN_AUDIT_RETENTION_DAYS", "audit-retention-days", func(s *Server, raw string) error {
		n, err := parseInt(raw)
		if err != nil {
			return err
		}
		s.Audit.RetentionDays = n
		return nil
	}},
	boolSetting("ENVPIN_MCP_ENABLED", "mcp", func(s *Server) *bool { return &s.MCP.Enabled }),
	boolSetting("ENVPIN_MCP_ALLOW_RUN", "mcp-allow-run", func(s *Server) *bool { return &s.MCP.AllowRun }),
	listSetting("ENVPIN_MCP_RUN_ALLOWLIST", "mcp-run-allowlist", func(s *Server) *[]string { return &s.MCP.RunAllowlist }),
}

// BindServerFlags registers every server setting as a flag on fs, plus --config.
// Only flags the user actually set (Changed) override env, file and defaults.
func BindServerFlags(fs *pflag.FlagSet) {
	d := DefaultServer()
	fs.String("config", "", "path to envpin-server.yaml (env: ENVPIN_CONFIG)")
	fs.String("address", d.Listen.Address, "address to listen on (env: ENVPIN_LISTEN_ADDRESS)")
	fs.Int("port", d.Listen.Port, "port to listen on (env: ENVPIN_LISTEN_PORT)")
	fs.StringSlice("allowed-cidrs", d.Listen.AllowedCIDRs, "allowed client subnets, comma separated (env: ENVPIN_LISTEN_ALLOWED_CIDRS)")
	fs.Bool("tls", d.TLS.Enabled, "enable TLS (env: ENVPIN_TLS_ENABLED)")
	fs.String("tls-cert", d.TLS.CertFile, "TLS certificate file; empty with --tls auto-generates a self-signed one (env: ENVPIN_TLS_CERT_FILE)")
	fs.String("tls-key", d.TLS.KeyFile, "TLS private key file (env: ENVPIN_TLS_KEY_FILE)")
	fs.String("data-dir", d.Storage.DataDir, "data directory (env: ENVPIN_STORAGE_DATA_DIR)")
	fs.String("unlock-mode", d.Unlock.Mode, "unlock mode: keyfile or password (env: ENVPIN_UNLOCK_MODE)")
	fs.String("key-file", d.Unlock.KeyFile, "master key file for keyfile mode (env: ENVPIN_UNLOCK_KEY_FILE)")
	fs.String("ui-idle-timeout", d.Session.UIIdleTimeout.String(), "web UI idle timeout, e.g. 15m (env: ENVPIN_SESSION_UI_IDLE_TIMEOUT)")
	fs.String("default-token-ttl", d.Session.DefaultTokenTTL.String(), "default token lifetime, e.g. 24h; 0 = no expiry (env: ENVPIN_SESSION_DEFAULT_TOKEN_TTL)")
	fs.Int("audit-retention-days", d.Audit.RetentionDays, "days to keep audit events (env: ENVPIN_AUDIT_RETENTION_DAYS)")
	fs.Bool("mcp", d.MCP.Enabled, "enable the MCP endpoint (env: ENVPIN_MCP_ENABLED)")
	fs.Bool("mcp-allow-run", d.MCP.AllowRun, "allow the MCP run_with_secrets tool (env: ENVPIN_MCP_ALLOW_RUN)")
	fs.StringSlice("mcp-run-allowlist", d.MCP.RunAllowlist, "commands MCP run_with_secrets may execute, comma separated (env: ENVPIN_MCP_RUN_ALLOWLIST)")
}

// flagRaw returns the string form of a changed flag, or ok=false.
func flagRaw(fs *pflag.FlagSet, name string) (string, bool) {
	if fs == nil {
		return "", false
	}
	f := fs.Lookup(name)
	if f == nil || !f.Changed {
		return "", false
	}
	if sv, ok := f.Value.(pflag.SliceValue); ok {
		return strings.Join(sv.GetSlice(), ","), true
	}
	return f.Value.String(), true
}

// LoadServer loads the server config. path "" means the --config flag (if set) or DefaultServerPath().
// A missing file is created with commented defaults (created=true).
// Precedence: flag (only flags that were set) > env > file > default. fs may be nil.
func LoadServer(path string, fs *pflag.FlagSet) (cfg *Server, created bool, err error) {
	if path == "" {
		if p, ok := flagRaw(fs, "config"); ok && p != "" {
			path = p
		} else {
			path = DefaultServerPath()
		}
	}
	path = ExpandHome(path)

	s := DefaultServer()
	s.Path = path

	data, rerr := os.ReadFile(path)
	switch {
	case rerr == nil:
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if derr := dec.Decode(&s); derr != nil && !errors.Is(derr, io.EOF) {
			return nil, false, fmt.Errorf("parse %s: %w", path, derr)
		}
		var extra yaml.Node
		if derr := dec.Decode(&extra); !errors.Is(derr, io.EOF) {
			if derr == nil {
				derr = errors.New("multiple YAML documents are not allowed")
			}
			return nil, false, fmt.Errorf("parse %s: %w", path, derr)
		}
		if ierr := checkIntFields(data); ierr != nil {
			return nil, false, fmt.Errorf("parse %s: %w", path, ierr)
		}
	case os.IsNotExist(rerr):
		if werr := secfile.WriteFile(path, []byte(defaultServerYAML(DefaultServer()))); werr != nil {
			return nil, false, fmt.Errorf("write default config %s: %w", path, werr)
		}
		created = true
	default:
		return nil, false, fmt.Errorf("read %s: %w", path, rerr)
	}
	s.Path = path

	for _, st := range settings {
		if raw, ok := os.LookupEnv(st.env); ok && raw != "" {
			if aerr := st.apply(&s, raw); aerr != nil {
				return nil, false, fmt.Errorf("%s: invalid value %q: %w", st.env, raw, aerr)
			}
		}
	}
	for _, st := range settings {
		if raw, ok := flagRaw(fs, st.flag); ok {
			if aerr := st.apply(&s, raw); aerr != nil {
				return nil, false, fmt.Errorf("--%s: invalid value %q: %w", st.flag, raw, aerr)
			}
		}
	}

	s.expandPaths()
	if verr := s.Validate(); verr != nil {
		return nil, false, verr
	}
	return &s, created, nil
}

// SaveServer writes cfg back to cfg.Path (owner-only).
func SaveServer(cfg *Server) error {
	if cfg == nil || cfg.Path == "" {
		return errors.New("config: no file path to save to")
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	header := "# ep server configuration. See https://github.com/kernelv5/envpin for details.\n"
	return secfile.WriteFile(cfg.Path, append([]byte(header), out...))
}

func yq(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func yList(l []string) string {
	if len(l) == 0 {
		return "[]"
	}
	q := make([]string, len(l))
	for i, v := range l {
		q[i] = yq(v)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// defaultServerYAML renders the first-run file with explanatory comments (SPEC 11 sample).
func defaultServerYAML(d Server) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# ep server configuration (created on first run).\n")
	w("# Every setting can also be set by flag (e.g. --port 8800) or env var (e.g. ENVPIN_LISTEN_PORT).\n")
	w("# Order of precedence: flag > env > file > default.\n\n")
	w("listen:\n")
	w("  address: %s            # 0.0.0.0 to accept remote clients (requires TLS)\n", d.Listen.Address)
	w("  port: %d\n", d.Listen.Port)
	w("  allowed_cidrs: %s       # e.g. [\"10.0.0.0/8\", \"192.168.1.0/24\"]; empty = allow all that reach the port\n", yList(d.Listen.AllowedCIDRs))
	w("tls:\n")
	w("  enabled: %t            # required when address is not loopback\n", d.TLS.Enabled)
	w("  cert_file: %s             # empty + enabled = auto-generate a self-signed cert\n", yq(d.TLS.CertFile))
	w("  key_file: %s\n", yq(d.TLS.KeyFile))
	w("storage:\n")
	w("  data_dir: %s\n", yq(d.Storage.DataDir))
	w("unlock:\n")
	w("  mode: %s             # keyfile | password\n", d.Unlock.Mode)
	w("  key_file: %s\n", yq(d.Unlock.KeyFile))
	w("session:\n")
	w("  ui_idle_timeout: %s\n", d.Session.UIIdleTimeout)
	w("  default_token_ttl: %s      # 0 = no expiry; agent tokens default to 24h\n", d.Session.DefaultTokenTTL)
	w("audit:\n")
	w("  retention_days: %d\n", d.Audit.RetentionDays)
	w("mcp:\n")
	w("  enabled: %t\n", d.MCP.Enabled)
	w("  allow_run: %t\n", d.MCP.AllowRun)
	w("  run_allowlist: %s\n", yList(d.MCP.RunAllowlist))
	return b.String()
}

// checkIntFields rejects non-integer values (e.g. 77.5, which yaml.v3 would truncate) in int settings.
func checkIntFields(data []byte) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil // syntax errors are reported by the main decode
	}
	for _, p := range [][2]string{{"listen", "port"}, {"audit", "retention_days"}} {
		sec := mapValue(root.Content[0], p[0])
		if sec == nil {
			continue
		}
		v := mapValue(sec, p[1])
		if v != nil && v.Kind == yaml.ScalarNode && v.Tag != "!!int" && v.Tag != "!!null" {
			return fmt.Errorf("line %d: %s.%s must be a whole number", v.Line, p[0], p[1])
		}
	}
	return nil
}

func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
