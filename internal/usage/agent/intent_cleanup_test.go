package agent

import (
	"context"
	"errors"
	"testing"
)

func TestInstallUsageAgentPersistsEnabledBeforeRegistration(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &fakePlatformInstaller{err: errors.New("install failed")}
	installer := &Installer{
		platform: platform, prepare: func() error { return nil },
		executable: func() (string, error) { return "/tmp/cursorhub", nil },
	}
	if err := installUsageAgent(context.Background(), NewIntentStore(), installer); err == nil {
		t.Fatal("registration failure hidden")
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || !desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
}

func TestUsageUpdateUsesDesiredIntentInsteadOfRegistrationPresence(t *testing.T) {
	isolateAgentTestHome(t)
	if err := NewIntentStore().SetDesired(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatformInstaller{present: true}
	restorer := new(cleanupOverlay)
	cleaner := cleanupForTest(t, platform, restorer)
	desired, err := cleaner.PrepareUpdate(context.Background())
	if err != nil || desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
	if platform.removed != 1 || restorer.calls != 1 {
		t.Fatalf("uninstalls=%d restores=%d", platform.removed, restorer.calls)
	}
	if err := cleaner.RollbackUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(platform.installed) != 0 || restorer.reapplies != 0 {
		t.Fatalf("disabled rollback installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
	}
}

func TestCleanupReconcileAppliesDesiredState(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			isolateAgentTestHome(t)
			if err := NewIntentStore().SetDesired(context.Background(), enabled); err != nil {
				t.Fatal(err)
			}
			platform := new(fakePlatformInstaller)
			restorer := new(cleanupOverlay)
			cleaner := cleanupForTest(t, platform, restorer)
			if err := cleaner.Reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			if enabled && (len(platform.installed) != 1 || restorer.reapplies != 1) {
				t.Fatalf("enabled installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
			}
			if !enabled && (platform.removed != 1 || restorer.calls != 1) {
				t.Fatalf("disabled uninstalls=%d restores=%d", platform.removed, restorer.calls)
			}
		})
	}
}

func TestCleanupReconcileMissingIntentDefaultsEnabled(t *testing.T) {
	isolateAgentTestHome(t)
	platform := new(fakePlatformInstaller)
	restorer := new(cleanupOverlay)
	if err := cleanupForTest(t, platform, restorer).Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(platform.installed) != 1 || restorer.reapplies != 1 {
		t.Fatalf("installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || !desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
}

func TestCleanupReconcileFailsClosedForCorruptIntent(t *testing.T) {
	isolateAgentTestHome(t)
	writeIntentFixture(t, `{"version":1,"enabled":true,"extra":true}`)
	platform := new(fakePlatformInstaller)
	restorer := new(cleanupOverlay)
	if err := cleanupForTest(t, platform, restorer).Reconcile(context.Background()); err == nil {
		t.Fatal("corrupt intent accepted")
	}
	if len(platform.installed) != 0 || platform.removed != 0 || restorer.calls != 0 || restorer.reapplies != 0 {
		t.Fatal("corrupt intent changed registration or overlay state")
	}
}

func TestDisableFailureDoesNotCreateMissingRegistration(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &fakePlatformInstaller{present: false}
	restorer := &cleanupOverlay{err: errors.New("restore failed")}
	if err := cleanupForTest(t, platform, restorer).SetEnabled(context.Background(), false); err == nil {
		t.Fatal("restore failure hidden")
	}
	if len(platform.installed) != 0 || restorer.reapplies != 0 {
		t.Fatalf("disable failure created registration: installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
}
