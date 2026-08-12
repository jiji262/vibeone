package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

func TestSettingsStoreMapsDetachedSnapshot(t *testing.T) {
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{"one"}
	backend := &settingsRepositoryStub{snapshot: store.SettingsSnapshot{Settings: settings, Revision: 7, Exists: true}}
	aliases := &aliasSinkStub{}
	adapter, err := NewSettingsStore(backend, aliases)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := adapter.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Exists || snapshot.Revision != 7 || snapshot.Settings.Sources.Codex.Roots[0] != "one" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	snapshot.Settings.Sources.Codex.Roots[0] = "mutated"
	if backend.snapshot.Settings.Sources.Codex.Roots[0] != "one" {
		t.Fatal("settings snapshot aliases store memory")
	}
	if aliases.calls != 1 {
		t.Fatalf("alias publish calls = %d", aliases.calls)
	}
}

func TestSettingsStoreMapsCASConflictAndClonesInput(t *testing.T) {
	backend := &settingsRepositoryStub{casErr: store.ErrSettingsConflict}
	aliases := &aliasSinkStub{}
	adapter, _ := NewSettingsStore(backend, aliases)
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{"root"}
	err := adapter.CompareAndSwap(context.Background(), 4, settings)
	if !errors.Is(err, usageService.ErrSettingsConflict) {
		t.Fatalf("CompareAndSwap() error = %v", err)
	}
	settings.Sources.ClaudeCode.Roots[0] = "mutated"
	if backend.saved.Sources.ClaudeCode.Roots[0] != "root" || backend.revision != 4 {
		t.Fatalf("saved settings=%#v revision=%d", backend.saved, backend.revision)
	}
	if aliases.calls != 0 {
		t.Fatal("conflicting settings published aliases")
	}
}

func TestSettingsStoreNormalizesPersistedTimestamps(t *testing.T) {
	local := time.FixedZone("UTC+8", 8*60*60)
	settings := usage.DefaultSettings()
	settings.UpdatedAt = time.Date(2026, 8, 10, 8, 0, 0, 0, local)
	settings.Pricing.EffectiveAt = time.Date(2026, 8, 10, 8, 0, 0, 0, local)
	backend := &settingsRepositoryStub{}
	aliases := &aliasSinkStub{}
	adapter, _ := NewSettingsStore(backend, aliases)
	if err := adapter.CompareAndSwap(context.Background(), 0, settings); err != nil {
		t.Fatal(err)
	}
	if backend.saved.UpdatedAt.Location() != time.UTC || backend.saved.Pricing.EffectiveAt.Location() != time.UTC {
		t.Fatalf("saved timestamps = %#v", backend.saved)
	}
	if aliases.calls != 1 {
		t.Fatalf("alias publish calls = %d", aliases.calls)
	}
}

func TestSettingsStoreRejectsNilAndCancellation(t *testing.T) {
	if _, err := NewSettingsStore(nil, &aliasSinkStub{}); err == nil {
		t.Fatal("NewSettingsStore(nil, aliases) succeeded")
	}
	if _, err := NewSettingsStore(&settingsRepositoryStub{}, nil); err == nil {
		t.Fatal("NewSettingsStore(store, nil) succeeded")
	}
	backend := &settingsRepositoryStub{}
	adapter, _ := NewSettingsStore(backend, &aliasSinkStub{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := adapter.Load(ctx)
	if !errors.Is(err, context.Canceled) || backend.loads != 0 {
		t.Fatalf("Load() error=%v loads=%d", err, backend.loads)
	}
}

type aliasSinkStub struct {
	aliases map[string]string
	calls   int
}

func (sink *aliasSinkStub) PublishModelAliases(aliases map[string]string) {
	sink.calls++
	sink.aliases = copyAliases(aliases)
}

type settingsRepositoryStub struct {
	snapshot store.SettingsSnapshot
	loadErr  error
	casErr   error
	loads    int
	revision uint64
	saved    usage.Settings
}

func (stub *settingsRepositoryStub) LoadSettings(context.Context) (store.SettingsSnapshot, error) {
	stub.loads++
	return stub.snapshot, stub.loadErr
}

func (stub *settingsRepositoryStub) CompareAndSwapSettings(_ context.Context, revision uint64, settings usage.Settings) error {
	stub.revision, stub.saved = revision, settings
	return stub.casErr
}
