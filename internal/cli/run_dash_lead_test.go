package cli

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

// D28: "--" is optional for `run` (PowerShell drops it inside the hook function), and
// everything from the first non-flag argument on belongs to the command.
func TestRunArgsWithAndWithoutDash(t *testing.T) {
	cases := []struct {
		args     []string
		wantTags []string
		wantArgv []string
	}{
		{[]string{"--tag", "a", "--", "npm", "test", "--watch"}, []string{"a"}, []string{"npm", "test", "--watch"}},
		{[]string{"--tag", "a", "npm", "test", "--watch"}, []string{"a"}, []string{"npm", "test", "--watch"}},
		{[]string{"npm", "--tag", "b"}, nil, []string{"npm", "--tag", "b"}},
		{[]string{"npm", "--", "x"}, nil, []string{"npm", "--", "x"}},
		{[]string{"--", "-weird"}, nil, []string{"-weird"}},
	}
	for _, tc := range cases {
		cmd := newRunCmd()
		var gotArgv []string
		cmd.RunE = func(c *cobra.Command, args []string) error { gotArgv = args; return nil }
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		tags, _ := cmd.Flags().GetStringArray("tag")
		if len(tags) == 0 {
			tags = nil
		}
		if !reflect.DeepEqual(tags, tc.wantTags) || !reflect.DeepEqual(gotArgv, tc.wantArgv) {
			t.Errorf("%v: tags=%v argv=%v, want tags=%v argv=%v", tc.args, tags, gotArgv, tc.wantTags, tc.wantArgv)
		}
	}
}
