package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// 托管清单的两项联动状态必须与 SyncClaudeIntegrations 的还原判据一致:为真时还原才会动文件,
// 还原之后为假。
func TestClaudeIntegrationsManagedTracksSyncState(t *testing.T) {
	targets := syncFixture(t)
	if vscode, desktop := ClaudeIntegrationsManaged(targets); vscode || desktop {
		t.Fatalf("从未联动时应都为假, got vscode=%t desktop=%t", vscode, desktop)
	}
	cfg := syncConfig(true, serverconfig.ClientIntegrationsConfig{VSCodeExtension: true, DesktopApp: true})
	if err := SyncClaudeIntegrations(cfg, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if vscode, desktop := ClaudeIntegrationsManaged(targets); !vscode || !desktop {
		t.Fatalf("联动生效时应都为真, got vscode=%t desktop=%t", vscode, desktop)
	}
	if err := SyncClaudeIntegrations(serverconfig.Config{}, targets, "", false); err != nil {
		t.Fatalf("sync restore: %v", err)
	}
	if vscode, desktop := ClaudeIntegrationsManaged(targets); vscode || desktop {
		t.Fatalf("还原后应都为假, got vscode=%t desktop=%t", vscode, desktop)
	}
}

// 他方写入的 primaryApiKey=any 没有我方接管记录,还原不会动它,清单也不能算在我方头上。
func TestClaudeIntegrationsManagedIgnoresForeignVSCodeMarker(t *testing.T) {
	targets := syncFixture(t)
	if err := os.MkdirAll(filepath.Dir(targets.VSCodeConfigPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targets.VSCodeConfigPath, []byte(`{"primaryApiKey":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if vscode, _ := ClaudeIntegrationsManaged(targets); vscode {
		t.Fatal("没有我方接管记录的 primaryApiKey 不应算作我方联动")
	}
}
