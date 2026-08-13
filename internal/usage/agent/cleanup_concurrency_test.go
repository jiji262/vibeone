package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

type blockingCleanupPlatform struct {
	queryStarted chan struct{}
	releaseQuery chan struct{}
	mu           sync.Mutex
	calls        []string
}

func (value *blockingCleanupPlatform) Install(context.Context, InstallSpec) error {
	value.mu.Lock()
	value.calls = append(value.calls, "install")
	value.mu.Unlock()
	return nil
}

func (value *blockingCleanupPlatform) Uninstall(context.Context) error {
	value.mu.Lock()
	value.calls = append(value.calls, "uninstall")
	value.mu.Unlock()
	return nil
}

func (value *blockingCleanupPlatform) Restart(context.Context) error { return nil }

func (value *blockingCleanupPlatform) IsInstalled(context.Context) (bool, error) {
	close(value.queryStarted)
	<-value.releaseQuery
	return true, nil
}

func TestCleanupOrphanSerializesAgainstConcurrentInstall(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &blockingCleanupPlatform{queryStarted: make(chan struct{}), releaseQuery: make(chan struct{})}
	cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
	missing := filepath.Join(t.TempDir(), "missing")
	cleaner.registeredExecutable = func() (string, error) { return missing, nil }
	orphanDone := make(chan error, 1)
	go func() { _, err := cleaner.CleanupOrphan(context.Background()); orphanDone <- err }()
	<-platform.queryStarted
	installDone := make(chan error, 1)
	go func() { installDone <- cleaner.Install(context.Background()) }()
	time.Sleep(10 * time.Millisecond)
	platform.mu.Lock()
	callsBeforeRelease := append([]string(nil), platform.calls...)
	platform.mu.Unlock()
	if len(callsBeforeRelease) != 0 {
		t.Fatalf("concurrent install entered orphan transaction: %#v", callsBeforeRelease)
	}
	close(platform.releaseQuery)
	if err := <-orphanDone; err != nil {
		t.Fatal(err)
	}
	if err := <-installDone; err != nil {
		t.Fatal(err)
	}
	platform.mu.Lock()
	defer platform.mu.Unlock()
	if want := []string{"uninstall", "install"}; !reflect.DeepEqual(platform.calls, want) {
		t.Fatalf("serialized calls = %#v, want %#v", platform.calls, want)
	}
}

type rollbackContextPlatform struct {
	installContextErr error
}

type blockingRegistrationPlatform struct {
	installStarted chan struct{}
	releaseInstall chan struct{}
	once           sync.Once
}

func (value *blockingRegistrationPlatform) Install(context.Context, InstallSpec) error {
	value.once.Do(func() { close(value.installStarted) })
	<-value.releaseInstall
	return nil
}

func (*blockingRegistrationPlatform) Uninstall(context.Context) error           { return nil }
func (*blockingRegistrationPlatform) Restart(context.Context) error             { return nil }
func (*blockingRegistrationPlatform) IsInstalled(context.Context) (bool, error) { return false, nil }

func TestControlLockCoversIntentAndRegistrationTransaction(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &blockingRegistrationPlatform{installStarted: make(chan struct{}), releaseInstall: make(chan struct{})}
	first := cleanupForTest(t, platform, new(cleanupOverlay))
	second := cleanupForTest(t, platform, new(cleanupOverlay))
	firstDone := make(chan error, 1)
	go func() { firstDone <- first.SetEnabled(context.Background(), true) }()
	<-platform.installStarted
	secondDone := make(chan error, 1)
	go func() { secondDone <- second.SetEnabled(context.Background(), false) }()
	time.Sleep(30 * time.Millisecond)
	data, err := os.ReadFile(appdata.UsageAgentIntentPath())
	if err != nil || !strings.Contains(string(data), `"enabled":true`) {
		t.Fatalf("second transaction crossed registration: data=%q err=%v", data, err)
	}
	close(platform.releaseInstall)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || desired {
		t.Fatalf("final desired=%v err=%v", desired, err)
	}
}

func TestCleanupTransactionWaitHonorsContext(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &blockingRegistrationPlatform{installStarted: make(chan struct{}), releaseInstall: make(chan struct{})}
	cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
	firstDone := make(chan error, 1)
	go func() { firstDone <- cleaner.SetEnabled(context.Background(), true) }()
	<-platform.installStarted
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	secondDone := make(chan error, 1)
	go func() { secondDone <- cleaner.SetEnabled(ctx, false) }()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			close(platform.releaseInstall)
			<-firstDone
			t.Fatalf("second transaction error = %v, want deadline exceeded", err)
		}
	case <-time.After(100 * time.Millisecond):
		close(platform.releaseInstall)
		<-firstDone
		<-secondDone
		t.Fatal("same-instance transaction ignored context while waiting")
	}
	close(platform.releaseInstall)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
}

func (value *rollbackContextPlatform) Install(ctx context.Context, _ InstallSpec) error {
	value.installContextErr = ctx.Err()
	return nil
}

func (*rollbackContextPlatform) Uninstall(context.Context) error           { return nil }
func (*rollbackContextPlatform) Restart(context.Context) error             { return nil }
func (*rollbackContextPlatform) IsInstalled(context.Context) (bool, error) { return true, nil }

type cancelingCleanupOverlay struct{ cancel context.CancelFunc }

func (value cancelingCleanupOverlay) RestoreUsageOverlays(context.Context) error {
	value.cancel()
	return errors.New("restore failed")
}

func (cancelingCleanupOverlay) ReapplyUsageOverlays(context.Context) error { return nil }

func TestCleanupRollbackUsesBoundedContextAfterCallerCancellation(t *testing.T) {
	isolateAgentTestHome(t)
	platform := new(rollbackContextPlatform)
	ctx, cancel := context.WithCancel(context.Background())
	cleaner := cleanupForTest(t, platform, cancelingCleanupOverlay{cancel: cancel})
	if err := cleaner.Uninstall(ctx); err == nil {
		t.Fatal("restore failure hidden")
	}
	if platform.installContextErr != nil {
		t.Fatalf("rollback inherited caller cancellation: %v", platform.installContextErr)
	}
}
