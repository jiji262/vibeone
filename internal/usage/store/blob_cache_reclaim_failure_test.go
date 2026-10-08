package store

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/logger"
	"cursor/internal/usage"
)

// 回收删不掉某个死会话文件时(只读属性、不可变标记、外部句柄),启动对账仍要跑完 CAS 回收、
// 清掉 startup_reconcile 健康标记;删除失败要连原因写进 app.log,文件留到下次。
func TestStartupReconcileSurvivesBlobCacheReclaimFailure(t *testing.T) {
	logs := captureStoreLogs(t)
	setUsageHome(t)
	db, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = db.Close() })
	orphan, err := NewBlobStore().Put(context.Background(), strings.NewReader("unreferenced startup orphan"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{orphan})
	lease, snapshot := createPreviousProcessSnapshot(t)
	sentinel := errors.New("reclaim removal failpoint")
	failReclaimRemovalOf(t, sentinel, snapshot)

	db.recoverMaintenanceOnOpen(context.Background())

	assertStartupReconcileGap(t, db, false)
	if exists, err := blobExistsForTest(orphan.ID); err != nil || exists {
		t.Fatalf("CAS orphan survived reconcile after reclaim failure: exists=%v err=%v", exists, err)
	}
	requireSecureFilePresent(t, snapshot, "snapshot whose removal failed is gone")
	requireSecureFilePresent(t, lease, "lease of a session with a kept snapshot was removed")
	if text := logs.joined(); !strings.Contains(text, sentinel.Error()) {
		t.Fatalf("app.log lines = %q, want the reclaim failure cause %q", text, sentinel)
	}
}

// 一个死会话的文件删不掉,不能挡住其他死会话的回收;删不掉的那个会话保留租约,
// 下次仍按死会话认领它的快照。
func TestReconcileReclaimContinuesPastRemovalFailure(t *testing.T) {
	captureStoreLogs(t)
	setUsageHome(t)
	db := openTestStore(t)
	stuckLease, stuckSnapshot := createPreviousProcessSnapshot(t)
	deadLease, deadSnapshot := createPreviousProcessSnapshot(t)
	failReclaimRemovalOf(t, errors.New("reclaim removal failpoint"), stuckSnapshot)

	report, err := testCachedBlobStore(1, 1).Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatalf("Reconcile() error = %v, want reclaim failure to be best-effort", err)
	}
	for _, relative := range []string{deadLease, deadSnapshot} {
		requireReportedTempRemoval(t, report, relative)
		requireSecureFileMissing(t, relative, "dead session file retained behind another session's failure: "+relative)
	}
	requireBlobCacheFilesKept(t, report, stuckLease, stuckSnapshot)
}

// failReclaimRemovalOf 让回收删除指定文件时返回 sentinel,其余文件照常删。
func failReclaimRemovalOf(t *testing.T, sentinel error, relatives ...string) {
	t.Helper()
	original := removeReclaimedBlobCacheUsageFile
	removeReclaimedBlobCacheUsageFile = func(relative string) error {
		for _, failing := range relatives {
			if filepath.Clean(relative) == filepath.Clean(failing) {
				return sentinel
			}
		}
		return original(relative)
	}
	t.Cleanup(func() { removeReclaimedBlobCacheUsageFile = original })
}

// storeLogRecorder 收集 slog 记录的消息文本。
type storeLogRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (recorder *storeLogRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *storeLogRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *storeLogRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *storeLogRecorder) Handle(_ context.Context, record slog.Record) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.messages = append(recorder.messages, record.Message)
	return nil
}

func (recorder *storeLogRecorder) joined() string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return strings.Join(recorder.messages, "\n")
}

// captureStoreLogs 把默认 logger 换成记录器,测试结束恢复。先 Init,免得首次打日志时被覆盖回去;
// 要在 setUsageHome 之前调用,app.log 才不会开在 t.TempDir 里(Windows 上删不掉开着的文件)。
func captureStoreLogs(t *testing.T) *storeLogRecorder {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	recorder := &storeLogRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return recorder
}
