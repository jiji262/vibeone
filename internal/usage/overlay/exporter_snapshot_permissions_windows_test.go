//go:build windows

package overlay

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestOriginalExporterPublicDACLAllowsWorldReadAndRejectsWorldWrite(t *testing.T) {
	user, err := currentOverlayUserSID()
	if err != nil {
		t.Fatal(err)
	}
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		mask    windows.ACCESS_MASK
		wantErr bool
	}{
		{"world read", windows.FILE_GENERIC_READ, false},
		{"world write", windows.FILE_WRITE_DATA, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dacl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{publicExporterAccess(world, test.mask)}, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = validateOriginalExporterPublicDACL(dacl, user)
			if (err != nil) != test.wantErr {
				t.Fatalf("DACL validation error = %v", err)
			}
		})
	}
}

func publicExporterAccess(sid *windows.SID, mask windows.ACCESS_MASK) windows.EXPLICIT_ACCESS {
	return windows.EXPLICIT_ACCESS{AccessPermissions: mask, AccessMode: windows.GRANT_ACCESS,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID,
			TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP, TrusteeValue: windows.TrusteeValueFromSID(sid)}}
}
