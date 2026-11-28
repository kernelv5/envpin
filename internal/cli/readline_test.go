package cli

import (
	"strings"
	"testing"
)

func TestReadLineDropsLeadingBOM(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "y\n", "y"},
		{"crlf", "y\r\n", "y"},
		{"bom", "\xef\xbb\xbfy\r\n", "y"},
		{"bom no newline", "\xef\xbb\xbfyes", "yes"},
		{"two boms", "\xef\xbb\xbf\xef\xbb\xbfy\r\n", "y"},
		{"boms only", "\xef\xbb\xbf\xef\xbb\xbf\n", ""},
		{"bom only in front", "a\xef\xbb\xbfb\n", "a\xef\xbb\xbfb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readLine(strings.NewReader(tc.in))
			if err != nil || got != tc.want {
				t.Fatalf("readLine(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}
