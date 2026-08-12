package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsageClientPathsStayInsidePrivateUsageStorage(t *testing.T) {
	root := UsageClientsRootPath()
	if want := filepath.Join(UsageDataRootPath(), "clients"); root != want {
		t.Fatalf("usage clients root = %q, want %q", root, want)
	}
	if got, want := UsageClientOriginalRootPath(), filepath.Join(root, "original"); got != want {
		t.Fatalf("usage client original root = %q, want %q", got, want)
	}
	if got, want := UsageClientBackupsRootPath(), filepath.Join(root, "backups"); got != want {
		t.Fatalf("usage client backups root = %q, want %q", got, want)
	}
	if got, want := UsageClientIntegrationStatePath(), filepath.Join(root, "integration_state.json"); got != want {
		t.Fatalf("usage client integration state = %q, want %q", got, want)
	}
}
