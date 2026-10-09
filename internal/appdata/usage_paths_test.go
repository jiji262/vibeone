package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsageScopedPathsRejectUnsafeComponents(t *testing.T) {
	if _, err := UsageProducerStatePath("../relay"); err == nil {
		t.Fatal("producer traversal must be rejected")
	}
	if _, err := UsageProducerStatePath(".."); err == nil {
		t.Fatal("dot-segment producer must be rejected")
	}
	if _, err := UsageBlobPath("sha256:../blob"); err == nil {
		t.Fatal("blob traversal must be rejected")
	}
}

func TestUsageScopedPathsStayInUsageRoot(t *testing.T) {
	producer, err := UsageProducerStatePath("relay-1")
	if err != nil || filepath.Dir(filepath.Dir(producer)) != UsageDataRootPath() {
		t.Fatalf("producer path = %q, err = %v", producer, err)
	}
	blob, err := UsageBlobPath("sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil || filepath.Dir(filepath.Dir(blob)) != UsageBlobsRootPath() {
		t.Fatalf("blob path = %q, err = %v", blob, err)
	}
	if UsageBridgeCursorPath() != UsageEventCursorPath() || UsageClaudeRawRootPath() != UsageClaudeRawBodyRootPath() {
		t.Fatal("compatibility aliases must retain fixed paths")
	}
}

func TestUsagePriceCatalogPathsStayOwnerOnlyUnderUsageRoot(t *testing.T) {
	if got, want := UsagePriceCatalogPath(), filepath.Join(UsageDataRootPath(), "price-catalog.json"); got != want {
		t.Errorf("catalog path = %q, want %q", got, want)
	}
	if got, want := UsagePriceCatalogTempPath(), filepath.Join(UsageTempRootPath(), "price-catalog.json.tmp"); got != want {
		t.Errorf("catalog temp path = %q, want %q", got, want)
	}
}

func TestUsageAgentLockPathStaysUnderUsageRoot(t *testing.T) {
	if got, want := UsageAgentLockPath(), filepath.Join(UsageDataRootPath(), "usage-agent.lock"); got != want {
		t.Fatalf("UsageAgentLockPath() = %q, want %q", got, want)
	}
}

func TestUsageDatabaseSidecarPathsStayUnderUsageRoot(t *testing.T) {
	for path, want := range map[string]string{
		UsageDatabaseWALPath(): UsageDatabasePath() + "-wal",
		UsageDatabaseSHMPath(): UsageDatabasePath() + "-shm",
	} {
		if path != want {
			t.Fatalf("database sidecar path = %q, want %q", path, want)
		}
	}
}

func TestAllUsageGettersAreCleanDescendants(t *testing.T) {
	paths := []string{
		UsageDatabasePath(), UsageBlobsRootPath(), UsageTempRootPath(), UsageCaptureSpoolRootPath(),
		UsageFanoutSpoolRootPath(), UsageClaudeRawBodyRootPath(), UsageClaudeRawRootPath(),
		UsageProducerStateRootPath(), UsageExportsRootPath(), UsageIPCTokenPath(), UsageEventCursorPath(),
		UsageBridgeCursorPath(), UsageOverlayPath(), UsageWindowsTaskXMLPath(), UsagePriceCatalogPath(),
		UsagePriceCatalogTempPath(), UsageAgentLockPath(),
		UsageCommunityPricePath(), UsageCommunityPriceMetaPath(), UsageCommunityPriceLockPath(),
	}
	producer, err := UsageProducerStatePath("agent")
	if err != nil {
		t.Fatal(err)
	}
	state, err := UsageOverlayStatePath("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := UsageOverlayLockPath("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, producer, state, lock, UsageRawRootPath())
	for _, path := range paths {
		relative, err := filepath.Rel(UsageDataRootPath(), path)
		if err != nil || filepath.IsAbs(relative) || relative == ".." || len(relative) > 2 && relative[:3] == ".."+string(filepath.Separator) {
			t.Fatalf("usage getter escaped root: %q (relative %q, err %v)", path, relative, err)
		}
		if filepath.Clean(relative) != relative {
			t.Fatalf("usage getter is not clean: %q", path)
		}
	}
}
