package client

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// wailsWindowsSaveCancel 模拟 Wails 在 Windows 上取消保存框的返回形态:空路径加 cfd.ErrorCancelled 原样透传。
// macOS 与 Linux 取消时是空路径、错误为 nil,见 TestSaveDiagnosticReportCancelledWritesNothing。
func wailsWindowsSaveCancel(saveDialogRequest) (string, error) {
	return "", errors.New("cancelled by user")
}

// Windows 上点取消:三条另存流程(诊断信息、配置导出、经 PromptSavePath 的用量导出)都按取消处理,
// 不报错、不写文件;否则界面会把用户自己点的取消显示成红色的「打开保存对话框失败」。
func TestSaveFlowsTreatWindowsCancelAsCancel(t *testing.T) {
	t.Run("diagnostics", func(t *testing.T) {
		fixture := newDiagnosticFixture(t)
		report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
		usePromptSavePath(t, wailsWindowsSaveCancel)
		if path, err := fixture.service.SaveDiagnosticReport(DiagnosticReportSaveOptions{ReportID: report.ID}); err != nil || path != "" {
			t.Fatalf("Windows 上取消保存应返回空路径且不报错: path=%q err=%v", path, err)
		}
	})
	t.Run("config export", func(t *testing.T) {
		service, configPath := newExportTestService(t)
		before := readFileOrFail(t, configPath)
		namesBefore := dirEntryNames(t, filepath.Dir(configPath))
		usePromptSavePath(t, wailsWindowsSaveCancel)
		if path, err := service.ExportConfig(); err != nil || path != "" {
			t.Fatalf("Windows 上取消导出应返回空路径且不报错: path=%q err=%v", path, err)
		}
		if readFileOrFail(t, configPath) != before || !slices.Equal(dirEntryNames(t, filepath.Dir(configPath)), namesBefore) {
			t.Fatalf("取消导出不应写任何文件")
		}
	})
	t.Run("PromptSavePath", func(t *testing.T) {
		usePromptSavePath(t, wailsWindowsSaveCancel)
		if path, err := PromptSavePath("vibeone-usage.csv"); err != nil || path != "" {
			t.Fatalf("用量导出复用的保存框在 Windows 上取消应返回空路径且不报错: path=%q err=%v", path, err)
		}
	})
}

// Windows 的取消只能按原文认(cfd 是 Wails 的 internal 包):对着 go.mod 钉住的 Wails 源码核对原文,
// 升级 Wails 后原文一变这里就红,不会悄悄退回「取消也报错」。假实现只能证明我们认得这段原文,证明不了 Wails 还这么写。
func TestWindowsSaveDialogCancelTextMatchesWails(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v3").Output()
	if err != nil {
		t.Fatalf("go list wails module: %v", err)
	}
	source := filepath.Join(strings.TrimSpace(string(out)), "internal", "go-common-file-dialog", "cfd", "errors.go")
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	want := "ErrorCancelled = errors.New(" + strconv.Quote(windowsSaveDialogCancelledText) + ")"
	if !strings.Contains(string(data), want) {
		t.Fatalf("Wails 的 cfd.ErrorCancelled 原文变了,windowsSaveDialogCancelledText 要跟着改:%s 里没有 %s", source, want)
	}
}
