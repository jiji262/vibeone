package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// stallTestTimeout 只服务「必须停滞失败」这一个断言方向。
const stallTestTimeout = 150 * time.Millisecond

type failingUsageLifecycle struct{}

func (failingUsageLifecycle) PrepareUpdate(context.Context) (bool, error) {
	return false, errors.New("boom")
}

func (failingUsageLifecycle) RollbackUpdate(context.Context) error { return nil }

// 安装器没能拉起：返回给界面的错误原文不变，事件多带 install_spawn_failed。
func TestInstallFailureCarriesErrorCode(t *testing.T) {
	recorder := &eventRecorder{}
	manager := NewManagerWithUsageLifecycle(nil, failingUsageLifecycle{})
	defer manager.Shutdown()
	manager.events = recorder.record
	info := &UpdateInfo{Version: "999.0.0"}
	manager.setState(StateReady, info, filepath.Join(t.TempDir(), "update.tar.gz"))

	err := manager.InstallReadyUpdate()
	assertErrorCode(t, err, codeInstallSpawnFailed, "prepare usage agent for update: boom")
	want := []string{
		`update:state {"state":"installing","version":"999.0.0"}`,
		`update:state {"state":"ready","version":"999.0.0"}`,
		`update:error {"state":"error","version":"999.0.0","error":"prepare usage agent for update: boom",` +
			`"prompt":true,"promptKind":"error","errorCode":"install_spawn_failed"}`,
	}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("事件 =\n%q\nwant\n%q", got, want)
	}
}

// 上一轮安装脚本失败的回执：原有字段逐字节不变，多带 previous_install_failed。
func TestPreviousInstallFailureCarriesErrorCode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-result.json")
	receipt := `{"from":"1.0.0","to":"1.1.0","status":"failed","error":"boom","at":"2026-09-09T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(receipt), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &eventRecorder{}
	manager := &Manager{events: recorder.record}

	manager.reportPreviousUpdate(path)

	want := []string{`update:state {"state":"error","error":"boom",` +
		`"message":"上次更新未能完成（v1.0.0 → v1.1.0），当前仍是 v1.0.0。详情见 logs/update.log。",` +
		`"prompt":true,"promptKind":"error","errorCode":"previous_install_failed"}`}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("事件 =\n%q\nwant\n%q", got, want)
	}
}

// 成功回执是常态路径：只记日志，不发任何事件。
func TestPreviousInstallSuccessStaysQuiet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-result.json")
	if err := os.WriteFile(path, []byte(`{"from":"1.0.0","to":"1.1.0","status":"success"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &eventRecorder{}
	manager := &Manager{events: recorder.record}

	manager.reportPreviousUpdate(path)

	if got := recorder.withoutProgress(); len(got) != 0 {
		t.Fatalf("成功回执发出了事件 %q", got)
	}
}
