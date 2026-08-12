package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage/otel"
)

func TestExporterSnapshotResolverRestoresRequestedIdentity(t *testing.T) {
	id, err := otel.NewExporterSnapshotID()
	if err != nil {
		t.Fatal(err)
	}
	catalog := &snapshotCatalogStub{snapshot: catalogTestSnapshot(t)}
	appender := NewCurrentFanoutAppender()
	resolver, err := NewExporterSnapshotResolver(ExporterSnapshotResolverConfig{
		Catalog: catalog, Appender: appender, LocalTokens: []string{"local-token"},
		LocalEndpoints: []string{otel.DefaultAddress},
	})
	if err != nil {
		t.Fatal(err)
	}
	planner, release, err := resolver.Resolve(context.Background(), string(id))
	if err != nil || release != nil || planner.SnapshotID() != string(id) {
		t.Fatalf("Resolve() = %T/%v/%v", planner, release, err)
	}
	if catalog.loaded != id {
		t.Fatalf("catalog loaded = %q, want %q", catalog.loaded, id)
	}
}

func TestExporterSnapshotResolverRejectsInvalidIdentityBeforeLoad(t *testing.T) {
	catalog := &snapshotCatalogStub{}
	resolver, err := NewExporterSnapshotResolver(ExporterSnapshotResolverConfig{
		Catalog: catalog, Appender: NewCurrentFanoutAppender(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolver.Resolve(context.Background(), "not-a-snapshot"); err == nil {
		t.Fatal("Resolve() accepted invalid snapshot identity")
	}
	if catalog.loads != 0 {
		t.Fatalf("invalid identity reached catalog %d times", catalog.loads)
	}
}

type snapshotCatalogStub struct {
	snapshot otel.OriginalExporterSnapshot
	loaded   otel.ExporterSnapshotID
	loads    int
}

func (catalog *snapshotCatalogStub) Load(
	_ context.Context, id otel.ExporterSnapshotID,
) (otel.OriginalExporterSnapshot, error) {
	catalog.loaded, catalog.loads = id, catalog.loads+1
	return catalog.snapshot, nil
}
