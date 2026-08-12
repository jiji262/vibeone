//go:build windows

package overlay

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ValidateOriginalExporterFileOwnerOnly requires one current-user allow ACE.
func ValidateOriginalExporterFileOwnerOnly(file *os.File) error {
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
	if err != nil || owner == nil || !owner.Equals(user) {
		return fmt.Errorf("original exporter TLS material has an unexpected owner")
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		return fmt.Errorf("original exporter TLS material is not owner-only")
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return fmt.Errorf("original exporter TLS material has an invalid DACL")
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !sid.Equals(user) {
		return fmt.Errorf("original exporter TLS material is not owner-only")
	}
	return nil
}

func currentOverlayUserSID() (*windows.SID, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	return user.User.Sid.Copy()
}
