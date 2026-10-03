package app

import (
	"context"
	"testing"
	"time"

	"cursor/internal/testhome"
	"cursor/internal/usage/agent"
)

// Manual probe: times each startup phase against the real user environment.
// Guarded by an env var so it never runs in CI. The leader lock protects
// against a concurrently running app.
func TestProbeRealRuntimeStartupPhases(t *testing.T) {
	testhome.RealHome(t, "VIBEONE_PROBE_REAL_RUNTIME", "set VIBEONE_PROBE_REAL_RUNTIME=1 to run against the real HOME")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	phase := time.Now()
	config, owner, err := buildUsageRuntimeConfig(ctx, productionUsageAgentDependencies())
	t.Logf("PHASE build(config: store.Open+compose) = %s err=%v", time.Since(phase), err)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.closeIfNeeded()

	phase = time.Now()
	runtime, err := agent.NewInProcess(config)
	t.Logf("PHASE NewInProcess = %s err=%v", time.Since(phase), err)
	if err != nil {
		t.Fatal(err)
	}

	phase = time.Now()
	err = runtime.Start(ctx)
	t.Logf("PHASE Start(leader+hooks+scheduler) = %s err=%v", time.Since(phase), err)
	if err != nil {
		t.Fatal(err)
	}

	phase = time.Now()
	_, err = runtime.Service().GetHealth(ctx)
	t.Logf("PHASE first GetHealth = %s err=%v", time.Since(phase), err)

	phase = time.Now()
	shutdownErr := runtime.Shutdown()
	t.Logf("PHASE Shutdown = %s err=%v", time.Since(phase), shutdownErr)
}
