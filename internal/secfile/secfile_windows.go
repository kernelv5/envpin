//go:build windows

package secfile

import (
	"golang.org/x/sys/windows"
)

func currentUserSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid.Copy()
}

// setOwnerOnly replaces the DACL with a protected one granting full control to the current user only.
func setOwnerOnly(path string, inherit bool) error {
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	flags := ""
	if inherit {
		flags = "OICI"
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	// Also make the current user the owner. From an elevated prompt Windows would
	// otherwise make the Administrators group the owner of new files. Setting the
	// owner can fail without the right privilege; the DACL alone still restricts access.
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION,
		sid, nil, dacl, nil); err == nil {
		return nil
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

func restrictFile(path string) error { return setOwnerOnly(path, false) }

func restrictDir(path string) error { return setOwnerOnly(path, true) }

func isPrivate(path string) (bool, error) {
	me, err := currentUserSID()
	if err != nil {
		return false, err
	}
	return isPrivateFor(path, me)
}

// isPrivateFor checks path as if the caller were me (a separate function so the
// service case - caller LocalSystem, file owned by the installing user - is testable).
func isPrivateFor(path string, me *windows.SID) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	// The file's owner counts as private too: when the Windows service (LocalSystem)
	// checks a key file created by the installing user, that user's entry is expected.
	owner, _, err := sd.Owner()
	if err != nil {
		owner = nil
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return false, err
	}
	if dacl == nil {
		return false, nil // NULL DACL = everyone has access
	}
	// LocalSystem runs the OS and can read any file regardless of ACLs; an explicit
	// SYSTEM entry (added by `ep server install` for the Windows service) does
	// not widen access.
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return false, err
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		sid := (*windows.SID)(unsafePointer(&ace.SidStart))
		if !sid.Equals(me) && !sid.Equals(system) && (owner == nil || !sid.Equals(owner)) {
			return false, nil
		}
	}
	return true, nil
}
