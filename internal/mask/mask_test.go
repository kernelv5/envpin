package mask

import "testing"

func TestValue(t *testing.T) {
	cases := map[string]string{
		"":                   Stars,
		"short":              Stars,
		"elevenchars":        Stars, // 11
		"twelve-chars":       "twel" + Stars,
		"s3cr3t-value-long":  "s3cr" + Stars,
		"пароль-пароль-xx":   "паро" + Stars, // runes, not bytes
		"sk-live-abcdef1234": "sk-l" + Stars,
	}
	for in, want := range cases {
		if got := Value(in); got != want {
			t.Errorf("Value(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDisplay(t *testing.T) {
	if Display("db.internal", false, false) != "db.internal" {
		t.Error("non-sensitive masked")
	}
	if Display("s3cr3t-value-x", true, false) != "s3cr"+Stars {
		t.Error("sensitive not masked")
	}
	if Display("s3cr3t-value-x", true, true) != "s3cr3t-value-x" {
		t.Error("security off still masked")
	}
}
