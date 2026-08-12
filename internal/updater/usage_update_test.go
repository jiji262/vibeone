package updater

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type usageLifecycleRecorder struct {
	calls   *[]string
	err     error
	enabled bool
}

func (value usageLifecycleRecorder) PrepareUpdate(context.Context) (bool, error) {
	*value.calls = append(*value.calls, "stop", "restore")
	return value.enabled, value.err
}

func (value usageLifecycleRecorder) RollbackUpdate(context.Context) error {
	*value.calls = append(*value.calls, "reinstall")
	return nil
}

func TestUsageUpdatePreparationRunsBeforeInstallerSpawn(t *testing.T) {
	var calls []string
	lifecycle := usageLifecycleRecorder{calls: &calls, enabled: true}
	err := prepareAndSpawnUsageUpdate(context.Background(), lifecycle, func(enabled bool) error {
		if !enabled {
			t.Fatal("enabled agent state was lost")
		}
		calls = append(calls, "replace")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop", "restore", "replace"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestUsageUpdateSpawnFailureReinstallsOldAgent(t *testing.T) {
	var calls []string
	lifecycle := usageLifecycleRecorder{calls: &calls, enabled: true}
	err := prepareAndSpawnUsageUpdate(context.Background(), lifecycle, func(enabled bool) error {
		if !enabled {
			t.Fatal("enabled agent state was lost")
		}
		calls = append(calls, "replace")
		return errors.New("spawn failed")
	})
	if err == nil || !strings.Contains(err.Error(), "spawn failed") {
		t.Fatalf("error = %v", err)
	}
	if want := []string{"stop", "restore", "replace", "reinstall"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestUsageUpdateDoesNotReinstallDisabledAgent(t *testing.T) {
	var calls []string
	lifecycle := usageLifecycleRecorder{calls: &calls, enabled: false}
	var spawnEnabled bool
	if err := prepareAndSpawnUsageUpdate(context.Background(), lifecycle, func(enabled bool) error {
		spawnEnabled = enabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if spawnEnabled {
		t.Fatal("disabled agent would be reinstalled")
	}
}

func TestUsageUpdateScriptsReinstallOnlyAfterReplacement(t *testing.T) {
	for name, fixture := range map[string]struct {
		script      string
		installCall string
	}{
		"darwin":  {darwinInstallerScript, "run_usage_install"},
		"linux":   {linuxInstallerScript, "run_usage_install"},
		"windows": {windowsInstallerScript, "Invoke-UsageAgentInstall"},
	} {
		t.Run(name, func(t *testing.T) {
			replaceAt := strings.Index(fixture.script, usageReplacementMarker)
			if replaceAt < 0 {
				t.Fatal("replacement marker is missing")
			}
			installAt := strings.Index(fixture.script[replaceAt:], fixture.installCall) + replaceAt
			startAt := strings.Index(fixture.script[replaceAt:], usageStartMarker) + replaceAt
			if installAt <= replaceAt || startAt <= installAt {
				t.Fatalf("update ordering missing: replace=%d install=%d start=%d", replaceAt, installAt, startAt)
			}
			if !strings.Contains(fixture.script, usageInstallArgument) {
				t.Fatal("usage install argument is missing")
			}
		})
	}
}
