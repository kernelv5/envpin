//go:build windows

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	winreg "golang.org/x/sys/windows/registry"
)

// removeBinary deletes the running program. Windows does not let a running program delete
// its own file, so a hidden helper deletes it a few seconds after this process has ended.
// With dedicatedDir the folder is removed too (only if empty by then) along with its entry
// in the user PATH.
func removeBinary(exe string, dedicatedDir bool) ([]string, error) {
	dir := filepath.Dir(exe)
	// The paths go into a cmd.exe command line: refuse the characters cmd treats specially.
	if strings.ContainsAny(exe, "\"&|<>^%!\r\n") {
		return nil, errors.New("its path has characters that cannot be handled safely; delete the file yourself")
	}
	var notes []string
	if dedicatedDir {
		removed, err := removeUserPathEntry(dir)
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("Could not change your user PATH (%v): remove %s from it yourself.", err, dir))
		case removed:
			notes = append(notes, fmt.Sprintf("Removed %s from your user PATH.", dir))
		}
	}
	script := `ping -n 4 127.0.0.1 >nul & del /f /q "` + exe + `"`
	if dedicatedDir {
		script += ` & rmdir "` + dir + `"`
	}
	// cmd.exe from the Windows system folder, not from ComSpec or PATH.
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return notes, err
	}
	c := exec.Command(filepath.Join(sys, "cmd.exe")) //nolint:gosec // G702: fixed system binary; the script holds only this program's own path, checked above
	c.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `/d /c "` + script + `"`,
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	c.Dir = os.TempDir() // not the folder that is about to be removed
	if err := c.Start(); err != nil {
		return notes, err
	}
	_ = c.Process.Release()
	notes = append(notes, fmt.Sprintf("The program %s is deleted a few seconds after this command ends.", exe))
	return notes, nil
}

// removeUserPathEntry removes dir from the PATH value of the current user and reports
// whether anything changed. Other entries, their order and the value type are kept.
func removeUserPathEntry(dir string) (bool, error) {
	k, err := winreg.OpenKey(winreg.CURRENT_USER, `Environment`, winreg.QUERY_VALUE|winreg.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	cur, typ, err := k.GetStringValue("Path")
	if err != nil {
		if errors.Is(err, winreg.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	val, changed := withoutPathEntry(cur, dir)
	if !changed {
		return false, nil
	}
	if typ == winreg.EXPAND_SZ {
		return true, k.SetExpandStringValue("Path", val)
	}
	return true, k.SetStringValue("Path", val)
}

// withoutPathEntry returns the ;-separated PATH value cur without the entries that name
// dir (compared without case, trailing backslash, quotes and with %VARS% expanded).
func withoutPathEntry(cur, dir string) (string, bool) {
	same := func(entry string) bool {
		e := strings.Trim(strings.TrimSpace(entry), "\"")
		if x, err := winreg.ExpandString(e); err == nil {
			e = x
		}
		return strings.EqualFold(strings.TrimRight(e, "\\"), strings.TrimRight(dir, "\\"))
	}
	var keep []string
	changed := false
	for _, entry := range strings.Split(cur, ";") {
		if entry != "" && same(entry) {
			changed = true
			continue
		}
		keep = append(keep, entry)
	}
	return strings.Join(keep, ";"), changed
}
