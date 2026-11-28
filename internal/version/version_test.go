package version

import "testing"

func TestCompatible(t *testing.T) {
	cases := []struct {
		client, server, min string
		ok                  bool
	}{
		{"1.0.0", "1.0.0", "1.0.0", true},
		{"1.2.0", "1.0.0", "1.0.0", true},
		{"1.0.0", "1.5.0", "1.1.0", false},
		{"2.0.0", "1.0.0", "1.0.0", false},
		{"v1.0.1-rc1", "1.0.0", "1.0.0", true},
		{"garbage", "1.0.0", "1.0.0", false},
	}
	for _, c := range cases {
		ok, msg := Compatible(c.client, c.server, c.min)
		if ok != c.ok {
			t.Errorf("Compatible(%q,%q,%q) = %v (%s), want %v", c.client, c.server, c.min, ok, msg, c.ok)
		}
	}
}
