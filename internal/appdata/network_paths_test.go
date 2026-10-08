package appdata

import (
	"path/filepath"
	"testing"
)

// network.json 独立于 config.yaml:不进配置归一化与前端往返,旧版本完全无感。
func TestNetworkSettingsFileLivesInDataRoot(t *testing.T) {
	if got, want := NetworkSettingsFilePath(), filepath.Join(DataRootPath(), "network.json"); got != want {
		t.Fatalf("network settings path = %q, want %q", got, want)
	}
}
