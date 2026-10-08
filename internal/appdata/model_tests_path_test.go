package appdata

import (
	"path/filepath"
	"testing"
)

// 测速结果文件独立放在 data 目录下,不进 config.yaml,也不进 usage 子树。
func TestModelTestResultsFilePathUnderDataRoot(t *testing.T) {
	if got, want := ModelTestResultsFilePath(), filepath.Join(DataRootPath(), "model-tests.json"); got != want {
		t.Fatalf("ModelTestResultsFilePath() = %q, want %q", got, want)
	}
}
