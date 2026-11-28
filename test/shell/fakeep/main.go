// Command fakeep stands in for the envpin binary in the shell hook tests.
// It records how the hook invoked it and replays what the test asks for:
//
//	ENVPIN_FAKE_LOG          file that receives one JSON line per call: hook value, args, stdin line
//	ENVPIN_FAKE_STDOUT_FILE  file whose content is copied to stdout (shell code for hooked calls)
//	ENVPIN_FAKE_EXIT         exit code (default 0)
//	ENVPIN_FAKE_STDIN        "1": read one line from stdin and log it
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
)

func main() {
	rec := map[string]any{"args": os.Args[1:]}
	if v, ok := os.LookupEnv("ENVPIN_HOOK"); ok {
		rec["hook"] = v
	} else {
		rec["hook"] = "-"
	}
	if v, ok := os.LookupEnv("ENVPIN_SHELLVARS"); ok {
		rec["shellvars"] = v
	} else {
		rec["shellvars"] = "-"
	}
	if os.Getenv("ENVPIN_FAKE_STDIN") == "1" {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		rec["stdin"] = line
	}
	if p := os.Getenv("ENVPIN_FAKE_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			b, _ := json.Marshal(rec)
			fmt.Fprintf(f, "%s\n", b)
			f.Close()
		}
	}
	if p := os.Getenv("ENVPIN_FAKE_STDOUT_FILE"); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			os.Stdout.Write(b)
		}
	}
	fmt.Fprintln(os.Stderr, "fakeep: stderr message")
	code, _ := strconv.Atoi(os.Getenv("ENVPIN_FAKE_EXIT"))
	os.Exit(code)
}
