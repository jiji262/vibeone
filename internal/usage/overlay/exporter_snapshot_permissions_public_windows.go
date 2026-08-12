//go:build windows

package overlay

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const originalExporterWriteAccess = windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA |
	windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | windows.DELETE | windows.WRITE_DAC |
	windows.WRITE_OWNER | windows.GENERIC_WRITE | windows.GENERIC_ALL

// ValidateOriginalExporterFilePublic permits public reads but only trusted
// writers in the file DACL.
func ValidateOriginalExporterFilePublic(file *os.File) error {
	user, err := currentOverlayUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !trustedOriginalExporterWriter(owner, user) {
		return fmt.Errorf("original exporter TLS material has an unexpected owner")
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		return fmt.Errorf("original exporter TLS material has an invalid DACL")
	}
	return validateOriginalExporterPublicDACL(dacl, user)
}

func validateOriginalExporterPublicDACL(dacl *windows.ACL, user *windows.SID) error {
	for index := uint32(0); index < uint32(dacl.AceCount); index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil || ace == nil {
			return fmt.Errorf("original exporter TLS material has an invalid DACL")
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("original exporter TLS material has an invalid DACL")
		}
		if ace.Mask&originalExporterWriteAccess == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !trustedOriginalExporterWriter(sid, user) {
			return fmt.Errorf("original exporter TLS material is publicly writable")
		}
	}
	return nil
}

func trustedOriginalExporterWriter(sid, user *windows.SID) bool {
	return sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}
