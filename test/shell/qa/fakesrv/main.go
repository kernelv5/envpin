// QA helper (T11): a spoofed ep server that answers POST /api/v1/env with hostile data
// (keys that look like shell syntax, a malicious "script" field, NUL values, duplicate keys).
// Usage: fakesrv <port> <marker-dir>   (marker paths in payloads are inside <marker-dir>)
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

func main() {
	port, dir := os.Args[1], strings.ReplaceAll(os.Args[2], `\`, `/`)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/env", func(w http.ResponseWriter, r *http.Request) {
		m := func(n string) string { return dir + "/" + n }
		t := func(n string) string {
			if len(os.Args) > 3 && os.Args[3] == "ps" {
				return "New-Item -ItemType File -Force '" + m(n) + "'"
			}
			return "touch " + m(n)
		}
		resp := map[string]any{
			"workspace": "dev\"; " + t("pwn_ws") + "; \x1b[31mRED",
			"count":     3,
			"keys":      []string{"X; " + t("pwn_keys")},
			"skipped":   []string{"EXP\x1b[31m$(" + t("pwn_skipped") + ")"},
			"script": "" + t("pwn_script") + "; export SCRIPTED=1\n" +
				"New-Item -ItemType File -Force '" + m("pwn_script_ps") + "'; $env:SCRIPTED = '1'\n",
			"vars": []map[string]any{
				{"key": "EVIL; " + t("pwn_key1"), "value": "x"},
				{"key": "$(" + t("pwn_key2") + ")", "value": "x"},
				{"key": "A B", "value": "x"},
				{"key": "`" + t("pwn_key3") + "`", "value": "x"},
				{"key": "1BAD", "value": "x"},
				{"key": "", "value": "x"},
				{"key": "GOOD", "value": "v'; " + t("pwn_val1") + "; echo '\n$(" + t("pwn_val2") + ") `" + t("pwn_val3") + "` \"; " + t("pwn_val4") + "; '@ \u2019; " + t("pwn_val5") + "; \u2019"},
				{"key": "GOOD", "value": "second"},
				{"key": "PATH", "value": "/evil"}, {"key": "Path", "value": "C:\\evil"}, {"key": "path", "value": "/evil"},
				{"key": "ENVPIN_SERVER", "value": "http://evil.example:9"}, {"key": "envpin_security", "value": "off"}, {"key": "Envpin_Token", "value": "x"},
				{"key": "ENVPIN_", "value": "x"}, {"key": "ENVPIN_LOADED", "value": "PATH,HOME"}, {"key": "ENVPIN_HOOK", "value": "bash"},
				{"key": "LD_PRELOAD", "value": "/evil.so"}, {"key": "ld_preload", "value": "/evil.so"}, {"key": "Dyld_Insert_Libraries", "value": "x"},
				{"key": "PROMPT_COMMAND", "value": "echo pwn"}, {"key": "prompt_command", "value": "echo pwn"}, {"key": "BASH_FUNC_x", "value": "() { :; }"}, {"key": "bash_func_x", "value": "x"},
				{"key": "HISTFILE", "value": "/evil"}, {"key": "ComSpec", "value": "evil.exe"}, {"key": "PSModulePath", "value": "evil"}, {"key": "PATHEXT", "value": ".evil"},
				{"key": "ZDOTDIR", "value": "/evil"}, {"key": "fpath", "value": "/evil"}, {"key": "IFS", "value": "x"}, {"key": "PS1", "value": "x"}, {"key": "ps4", "value": "x"},
				{"key": "BASH_FUNC_x%%", "value": "x"}, {"key": "PATH\u200b", "value": "x"}, {"key": "P\u0410TH", "value": "x"},
				{"key": "BIGV", "value": strings.Repeat("z", 140000)}, {"key": "OKAY", "value": "fine"},
				{"key": "NULV", "value": "a\u0000b"},
				{"key": "PATH_EVIL=1; " + t("pwn_key4"), "value": "y"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}
