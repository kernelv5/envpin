// Command auditdump is a QA helper: it opens a (stopped) server's data directory with the
// key file and prints every audit event as one line, flagging events that contain any of
// the given forbidden strings (secret values) in any field.
//
//	go run ./test/api/auditdump <data_dir> <master.key> [forbidden ...]
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: auditdump <data_dir> <master.key> [forbidden...]")
		os.Exit(2)
	}
	st, err := store.Open(filepath.Join(os.Args[1], "envpin.db"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer st.Close()
	kek, err := crypto.ReadKeyFile(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := st.Unlock(kek); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	evs, err := st.QueryAudit(store.AuditFilter{Limit: 100000})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bad := 0
	for _, e := range evs {
		line := fmt.Sprintf("%s user=%q tok=%q/%q ip=%s ws=%q key=%q action=%s result=%s detail=%q",
			e.Time.Format("15:04:05.000"), e.User, e.TokenID, e.TokenLabel, e.IP, e.Workspace, e.Key, e.Action, e.Result, e.Detail)
		for _, f := range os.Args[3:] {
			if f != "" && strings.Contains(line, f) {
				bad++
				fmt.Println("VALUE-IN-AUDIT:", f)
			}
		}
		fmt.Println(line)
	}
	fmt.Printf("TOTAL %d events, %d forbidden-string hits\n", len(evs), bad)
}
