package client

import (
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// 升级用户普遍带着陈旧条目:它不算上次退出留下的改动,启动不能误报,清单也不能说还有待还原项。
func TestLaunchResidueIgnoresStaleSnapshotEntry(t *testing.T) {
	service, home := residueTestService(t)
	writeLiveFile(t, filepath.Join(home, ".claude", "settings.json"), takenOverOriginal)
	leaveStaleEntry(t, service, serverconfig.ClientClaudeCode)
	staleCodexHome(t, service, home)

	service.CaptureLaunchResidue()
	residue := service.GetLaunchResidue()
	if residue.State != launchResidueClean || residue.Footprint.Pending {
		t.Fatalf("陈旧条目不应算启动残留, got %+v", residue)
	}
	for _, clientID := range managedClientIDs() {
		state := clientResidue(residue.Footprint, clientID)
		if !state.SnapshotCaptured || !state.SnapshotStale {
			t.Fatalf("%s 应标成陈旧条目, got %+v", clientID, state)
		}
	}
}

// 条目还在、live 仍带我方值(没有占位 key,Managed 为假)时照旧算待还原:收窄判据不能把它漏掉。
func TestFootprintCountsEntryWhoseLiveStillCarriesOurValues(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, takenOverOriginal)
	leaveStaleEntry(t, service, serverconfig.ClientClaudeCode)
	writeLiveFile(t, claudePath, `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:18081/claude"}}`)

	footprint := service.GetManagedFootprint()
	state := clientResidue(footprint, serverconfig.ClientClaudeCode)
	if state.Managed || state.SnapshotStale || !footprint.Pending {
		t.Fatalf("live 仍带我方地址时条目应算待还原, got %+v", footprint)
	}
}
