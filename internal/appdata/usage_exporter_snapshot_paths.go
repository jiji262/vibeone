package appdata

import (
	"fmt"
	"path/filepath"
	"strings"
)

const usageExporterSnapshotCatalogDir = "otel-exporter-snapshots"

// UsageExporterSnapshotCatalogRootPath returns the private durable snapshot catalog.
func UsageExporterSnapshotCatalogRootPath() string {
	return filepath.Join(UsageDataRootPath(), usageExporterSnapshotCatalogDir)
}

// UsageExporterSnapshotCatalogEntryPath returns one catalog entry path.
func UsageExporterSnapshotCatalogEntryPath(snapshotID string) (string, error) {
	if !isSafeUsageToken(snapshotID) || strings.Contains(snapshotID, ".") {
		return "", fmt.Errorf("invalid exporter snapshot id %q", snapshotID)
	}
	return filepath.Join(UsageExporterSnapshotCatalogRootPath(), snapshotID+".json"), nil
}
