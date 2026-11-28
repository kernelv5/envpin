package config

import "testing"

// BUG candidates: yaml.v3 leniency - a fractional port is truncated and extra YAML documents are ignored.
func TestQAYAMLLeniency(t *testing.T) {
	isolate(t)
	if cfg, _, err := LoadServer(writeCfg(t, "listen:\n  port: 77.5\n"), nil); err == nil {
		t.Errorf("fractional port 77.5 silently accepted as %d", cfg.Listen.Port)
	}
	if _, _, err := LoadServer(writeCfg(t, "---\nlisten: {port: 1}\n---\nlisten: {port: 2}\n"), nil); err == nil {
		t.Errorf("second YAML document silently ignored")
	}
}
