package appdata

import "path/filepath"

// UsageClientsRootPath returns private snapshots and backups for managed clients.
func UsageClientsRootPath() string { return filepath.Join(UsageDataRootPath(), "clients") }

func UsageClientOriginalRootPath() string {
	return filepath.Join(UsageClientsRootPath(), "original")
}

func UsageClientBackupsRootPath() string {
	return filepath.Join(UsageClientsRootPath(), "backups")
}

func UsageClientIntegrationStatePath() string {
	return filepath.Join(UsageClientsRootPath(), "integration_state.json")
}
