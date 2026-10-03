package app

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/testhome"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

func TestProbeStoreOpenPhases(t *testing.T) {
	testhome.RealHome(t, "VIBEONE_PROBE_REAL_RUNTIME", "set VIBEONE_PROBE_REAL_RUNTIME=1 to run against the real HOME")
	ctx := context.Background()
	phase := time.Now()
	database, err := store.Open(ctx, appdata.UsageDatabasePath())
	t.Logf("PHASE store.Open = %s err=%v", time.Since(phase), err)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	phase = time.Now()
	catalog, err := usageruntime.OpenExporterSnapshotCatalog()
	t.Logf("PHASE OpenExporterSnapshotCatalog = %s err=%v", time.Since(phase), err)
	if err == nil {
		defer catalog.Close()
	}

	phase = time.Now()
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	t.Logf("PHASE buildUsageAgentAdapters = %s err=%v", time.Since(phase), err)
	if err != nil {
		t.Fatal(err)
	}

	phase = time.Now()
	_, _, _, err = buildUsageCollection(usageCollectionInput{ctx: ctx, database: database,
		blobs: store.NewBlobStore(), pricing: adapters.pricing, ingest: adapters.ingest})
	t.Logf("PHASE buildUsageCollection = %s err=%v", time.Since(phase), err)

	phase = time.Now()
	health, healthErr := adapters.repository.GetHealth(ctx)
	t.Logf("PHASE raw repository.GetHealth = %s err=%v gaps=%d", time.Since(phase), healthErr, len(health.Gaps))
}
