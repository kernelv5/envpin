package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
	"gopkg.in/yaml.v3"
)

// Client is the per-user client configuration (~/.envpin/config.yaml).
// It holds only what is stored in the file; env overrides are applied by Resolve.
type Client struct {
	Server         string   `yaml:"server,omitempty"` // base URL, e.g. http://127.0.0.1:7700
	Token          string   `yaml:"token,omitempty"`
	Workspace      string   `yaml:"workspace,omitempty"`
	TLSFingerprint string   `yaml:"tls_fingerprint,omitempty"` // SHA-256 hex of a pinned self-signed server cert
	ClipboardClear Duration `yaml:"clipboard_clear,omitempty"` // default 20s when zero
	Path           string   `yaml:"-"`
}

// Client defaults.
const (
	DefaultServerURL      = "http://127.0.0.1:7700"
	DefaultWorkspace      = "default"
	DefaultClipboardClear = 20 * time.Second
)

// ClientPath is ENVPIN_CLIENT_CONFIG if set, else <home>/.envpin/config.yaml (all OSes).
func ClientPath() string {
	if p := os.Getenv("ENVPIN_CLIENT_CONFIG"); p != "" {
		return ExpandHome(p)
	}
	return filepath.Join(homeDir(), ".envpin", "config.yaml")
}

// LoadClient reads the client config. A missing file yields an empty Client with Path set.
func LoadClient() (*Client, error) {
	c := &Client{Path: ClientPath()}
	data, err := os.ReadFile(c.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, fmt.Errorf("read %s: %w", c.Path, err)
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", c.Path, err)
	}
	c.Path = ClientPath()
	return c, nil
}

// Save writes the file values (never env overrides) owner-only.
func (c *Client) Save() error {
	path := c.Path
	if path == "" {
		path = ClientPath()
	}
	out, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := secfile.WriteFile(path, out); err != nil {
		return fmt.Errorf("write client config: %w", err)
	}
	c.Path = path
	return nil
}

// Resolved is the effective client configuration after env overrides.
type Resolved struct {
	Server, Token, Workspace                      string
	ServerFromEnv, TokenFromEnv, WorkspaceFromEnv bool
	TLSFingerprint                                string
	ClipboardClear                                time.Duration
}

// Resolve applies ENVPIN_SERVER / ENVPIN_TOKEN / ENVPIN_WORKSPACE over the file, then defaults.
func (c *Client) Resolve() Resolved {
	r := Resolved{
		Server:         c.Server,
		Token:          c.Token,
		Workspace:      c.Workspace,
		TLSFingerprint: c.TLSFingerprint,
		ClipboardClear: c.ClipboardClear.D(),
	}
	if v := os.Getenv("ENVPIN_SERVER"); v != "" {
		r.Server, r.ServerFromEnv = v, true
	}
	if v := os.Getenv("ENVPIN_TOKEN"); v != "" {
		r.Token, r.TokenFromEnv = v, true
	}
	if v := os.Getenv("ENVPIN_WORKSPACE"); v != "" {
		r.Workspace, r.WorkspaceFromEnv = v, true
	}
	r.Server = strings.TrimRight(r.Server, "/")
	if r.Server == "" {
		r.Server = DefaultServerURL
	}
	if r.Workspace == "" {
		r.Workspace = DefaultWorkspace
	}
	if r.ClipboardClear <= 0 {
		r.ClipboardClear = DefaultClipboardClear
	}
	return r
}
