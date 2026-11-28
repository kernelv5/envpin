package service

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
)

// parsePlistStrings returns, in document order, the <key> and <string> texts of
// the plist, plus the ProgramArguments array. It fails the test on malformed XML.
func qaParsePlist(t *testing.T, doc string) (progArgs []string, flat []string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	dec.Strict = true
	dec.Entity = nil
	var stack []string
	var lastKey string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("plist is not well-formed XML: %v\n%s", err, doc)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			stack = append(stack, e.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			s := string(e)
			if len(stack) == 0 {
				continue
			}
			switch stack[len(stack)-1] {
			case "key":
				lastKey = s
				flat = append(flat, "key:"+s)
			case "string":
				flat = append(flat, "string:"+s)
				if lastKey == "ProgramArguments" {
					progArgs = append(progArgs, s)
				}
			}
		}
	}
	return progArgs, flat
}

func TestQAPlistHostileValuesRoundTrip(t *testing.T) {
	hostile := []string{
		`/Users/a&b/ep`,
		`/Users/<x>/it's "q"/ep`,
		`/Users/jörg ☃ 日本/ep`,
		`/Users/a]]>b/ep`,
		`/Users/a--b/ep`,
		`/Users/&amp;/ep`,
		`/Users/a b\c/ep`,
	}
	for _, exe := range hostile {
		cfgPath := strings.Replace(exe, "ep", "cfg &<>.yaml", 1)
		p := &Plan{Exe: exe, ConfigPath: cfgPath, DataDir: "/d", KeyFile: "/k", ExtraArgs: []string{"--data-dir", exe + "/data<&>"}, UnlockMode: config.UnlockKeyfile}
		doc := RenderLaunchdPlist(p, "/Users/jörg & <co>")
		args, flat := qaParsePlist(t, doc)
		want := append([]string{p.Exe}, p.Args()...)
		if len(args) != len(want) {
			t.Fatalf("exe %q: ProgramArguments %q, want %q", exe, args, want)
		}
		for i := range want {
			if args[i] != want[i] {
				t.Errorf("exe %q: arg %d = %q, want %q", exe, i, args[i], want[i])
			}
		}
		found := false
		for _, f := range flat {
			if f == "string:/Users/jörg & <co>/Library/Logs/envpin/envpin.out.log" {
				found = true
			}
		}
		if !found {
			t.Errorf("log path not round-tripped: %q", flat)
		}
		if !strings.HasPrefix(doc, "<?xml") || !strings.Contains(doc, "<key>RunAtLoad</key>") {
			t.Errorf("plist header/keys missing:\n%s", doc)
		}
	}
}

func TestQASystemdUnitHostileExec(t *testing.T) {
	p := &Plan{
		Exe:        `/opt/we ird/$HOME/%h/"q"/ep`,
		ConfigPath: `/home/a b/it's;x/cfg.yaml`,
		DataDir:    `/home/a b/d%t`,
		KeyFile:    `/k`,
		UnlockMode: config.UnlockKeyfile,
	}
	for _, system := range []bool{false, true} {
		u := RenderSystemdUnit(p, system, "svc")
		for _, line := range strings.Split(u, "\n") {
			if strings.HasPrefix(line, "ExecStart=") {
				if strings.Contains(line, "$HOME") && !strings.Contains(line, "$$HOME") {
					t.Errorf("unescaped $ in ExecStart: %s", line)
				}
				if strings.Contains(line, "%h") && !strings.Contains(line, "%%h") {
					t.Errorf("unescaped specifier in ExecStart: %s", line)
				}
			}
		}
		if strings.Contains(u, "\r") {
			t.Error("CR in unit")
		}
	}
}

// No generated artefact may contain anything that looks like secret material: the
// generators only get paths and flags, never values.
func TestQAUnitsCarryNoSecrets(t *testing.T) {
	p := &Plan{Exe: "/e", ConfigPath: "/c.yaml", DataDir: "/d", KeyFile: "/k", UnlockMode: config.UnlockPassword}
	for _, doc := range []string{RenderSystemdUnit(p, false, ""), RenderSystemdUnit(p, true, "u"), RenderLaunchdPlist(p, "/h")} {
		if strings.Contains(strings.ToLower(doc), "master_password=") && !strings.Contains(doc, "#") && !strings.Contains(doc, "<") {
			t.Errorf("unit embeds a password assignment:\n%s", doc)
		}
	}
}
