package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cursor/internal/bridge"
	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

func TestDesktopGapCloseFailureProjectsToUIHealthAndClearsOnRetry(t *testing.T) {
	desktop, _, _ := desktopUsageForLifecycleTest(t)
	health := usageRuntime.NewRuntimeHealth()
	desktop.runtimeHealth = health
	service, err := desktop.BindUsageService(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []desktopGapFailure{
		{err: errors.New("persist failed: TOKEN=secret"), code: "capture_gap_persist_failed", persist: true},
		{err: errors.New("close failed: TOKEN=secret"), code: "capture_gap_spool_close_failed"},
	} {
		recordDesktopGap(t, health, failure)
		assertDesktopHealthCode(t, service, failure.code)
		recordDesktopGap(t, health, desktopGapFailure{})
		assertDesktopHealthCode(t, service, "")
	}
}

type desktopGapFailure struct {
	err     error
	code    string
	persist bool
}

func recordDesktopGap(t *testing.T, health *usageRuntime.RuntimeHealth, failure desktopGapFailure) {
	t.Helper()
	sink, err := usageRuntime.NewCaptureGapSinkWithHealth(func() (usageRuntime.RelayDurableSpool, error) {
		return &desktopGapSpool{failure: failure}, nil
	}, health)
	if err != nil {
		t.Fatal(err)
	}
	err = sink.RecordSequenceGap(context.Background(), realtime.SequenceGap{
		ProducerID: "desktop", SourceID: "relay", Reason: "queue_gap", SequenceStart: 1, SequenceEnd: 1,
	})
	if !errors.Is(err, failure.err) {
		t.Fatalf("gap error=%v want=%v", err, failure.err)
	}
}

func assertDesktopHealthCode(t *testing.T, service *bridge.UsageService, code string) {
	t.Helper()
	health, err := service.GetUsageHealth()
	wrongCode := code != "" && health.Agent.LastError != code
	uncleared := code == "" && strings.HasPrefix(health.Agent.LastError, "capture_gap_")
	if err != nil || wrongCode || uncleared {
		t.Fatalf("UI health=%#v error=%v want-code=%q", health.Agent, err, code)
	}
}

type desktopGapSpool struct{ failure desktopGapFailure }

func (spool *desktopGapSpool) SubmitDurable(context.Context, realtime.CaptureEnvelope) error {
	if spool.failure.persist {
		return spool.failure.err
	}
	return nil
}
func (spool *desktopGapSpool) Close() error {
	if !spool.failure.persist {
		return spool.failure.err
	}
	return nil
}
