package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsageOTelTokenPathIsDedicatedAndUnderUsageRoot(t *testing.T) {
	if got, want := UsageOTelTokenPath(), filepath.Join(UsageDataRootPath(), "otel.token"); got != want {
		t.Fatalf("UsageOTelTokenPath() = %q, want %q", got, want)
	}
	if UsageOTelTokenPath() == UsageIPCTokenPath() {
		t.Fatal("OTel token path must differ from the usage IPC token path")
	}
}
