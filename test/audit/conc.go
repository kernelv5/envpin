//go:build ignore

// Concurrency + response-header check for GET /audit. Usage: go run test/audit/conc.go <binary> <scratch>
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	bin, dir := os.Args[1], os.Args[2]
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o700)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(bin, "server", "--data-dir", filepath.Join(dir, "data"), "--key-file", filepath.Join(dir, "master.key"), "--port", strconv.Itoa(port), "--config", filepath.Join(dir, "c.yaml"))
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "APPDATA="+home, "ENVPIN_CONFIG="+filepath.Join(dir, "c.yaml"))
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	for i := 0; i < 100; i++ {
		if r, err := http.Get(base + "/api/v1/health"); err == nil {
			r.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cb, _ := os.ReadFile(filepath.Join(dir, "data", "admin-token.txt"))
	var tok string
	for _, ln := range strings.Split(string(cb), "\n") {
		if v, ok := strings.CutPrefix(ln, "admin_token="); ok {
			tok = v
		}
	}
	do := func(m, p, body string) (*http.Response, []byte) {
		req, _ := http.NewRequest(m, base+p, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			panic(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, b
	}
	do("POST", "/api/v1/workspaces", `{"name":"w"}`)
	do("PUT", "/api/v1/workspaces/w/items/K", `{"value":"v"}`)
	const N = 300
	var wg sync.WaitGroup
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			do("GET", "/api/v1/workspaces/w/items/K", "")
			do("GET", "/api/v1/audit?limit=5", "") // concurrent readers of the log
		}()
	}
	wg.Wait()
	r, b := do("GET", "/api/v1/audit?action=read&key=K&limit=1000", "")
	var out struct {
		Count  int `json:"count"`
		Events []struct{ ID string }
	}
	json.Unmarshal(b, &out)
	ids := map[string]bool{}
	for _, e := range out.Events {
		ids[e.ID] = true
	}
	fmt.Printf("concurrent reads: %d sent, %d audited (unique ids %d)\n", N, out.Count, len(ids))
	if out.Count != N || len(ids) != N {
		fmt.Println("FAIL: audit events lost or duplicated under concurrency")
		os.Exit(1)
	}
	fmt.Println("headers:")
	for _, h := range []string{"Content-Type", "Cache-Control", "X-Content-Type-Options", "X-Envpin-Version", "Pragma"} {
		fmt.Printf("  %s: %q\n", h, r.Header.Get(h))
	}
	fmt.Println("PASS")
}
