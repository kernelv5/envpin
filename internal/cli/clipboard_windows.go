//go:build windows

package cli

import (
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
)

// The scripts are fixed text: the value arrives on stdin as raw UTF-8 bytes (never as an
// argument) and is returned base64-encoded, which avoids console code page problems.
const (
	psWrite = `$ErrorActionPreference='Stop';` +
		`$i=[Console]::OpenStandardInput();$m=New-Object System.IO.MemoryStream;$i.CopyTo($m);` +
		`$t=(New-Object System.Text.UTF8Encoding($false)).GetString($m.ToArray());` +
		`if($t.Length -eq 0){Set-Clipboard -Value $null}else{Set-Clipboard -Value $t}`
	psRead = `$ErrorActionPreference='Stop';` +
		`$t=Get-Clipboard -Raw;if($null -eq $t){''}else{` +
		`[Convert]::ToBase64String((New-Object System.Text.UTF8Encoding($false)).GetBytes([string]$t))}`
	psClear = `$ErrorActionPreference='Stop';Set-Clipboard -Value $null`
)

func detectClipboard() (clipboard, error) {
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, errors.New("clipboard unavailable: powershell.exe was not found")
	}
	base := []string{"-NoProfile", "-NonInteractive", "-Command"}
	spec := func(script string) cmdSpec { return cmdSpec{ps, append(append([]string{}, base...), script)} }
	clr := spec(psClear)
	return &execClipboard{
		label: "PowerShell clipboard",
		write: spec(psWrite),
		read:  spec(psRead),
		clear: &clr,
		decode: func(b []byte) (string, error) {
			s := strings.TrimSpace(string(b))
			if s == "" {
				return "", nil
			}
			raw, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return "", errors.New("unexpected clipboard reply")
			}
			return string(raw), nil
		},
	}, nil
}
