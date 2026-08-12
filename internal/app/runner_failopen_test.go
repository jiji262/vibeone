package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"cursor/internal/bridge"
	usageRuntime "cursor/internal/usage/runtime"
)

func TestDesktopStartsProxyWhenUsageCaptureStartFails(t *testing.T) {
	secret := errors.New("open /private/usage-spool: TOKEN=secret")
	calls := []string{}
	logged := ""
	err := startDesktopModelProxy(context.Background(), desktopProxyStartConfig{
		startCapture: func(context.Context) error { calls = append(calls, "capture"); return secret },
		startProxy:   func() error { calls = append(calls, "proxy"); return nil },
		logCaptureFailure: func(message string) {
			calls = append(calls, "log")
			logged = message
		},
	})
	if err != nil || !reflect.DeepEqual(calls, []string{"capture", "log", "proxy"}) {
		t.Fatalf("start error=%v calls=%v", err, calls)
	}
	if logged == "" || strings.Contains(logged, secret.Error()) || strings.Contains(logged, "TOKEN") {
		t.Fatalf("usage failure log was not sanitized: %q", logged)
	}
}

func TestDesktopStartsUsageCaptureBeforeProxyAndReturnsProxyFailure(t *testing.T) {
	proxyErr := errors.New("proxy bind failed")
	calls := []string{}
	err := startDesktopModelProxy(context.Background(), desktopProxyStartConfig{
		startCapture: func(context.Context) error { calls = append(calls, "capture"); return nil },
		startProxy:   func() error { calls = append(calls, "proxy"); return proxyErr },
	})
	if !errors.Is(err, proxyErr) {
		t.Fatalf("proxy start error = %v", err)
	}
	if !reflect.DeepEqual(calls, []string{"capture", "proxy"}) {
		t.Fatalf("successful capture ordering = %v", calls)
	}
}

func TestDesktopStartsProxyWhenUsageCapturePreparationFails(t *testing.T) {
	for _, test := range usagePreparationFailureCases() {
		t.Run(test.name, func(t *testing.T) {
			runUsagePreparationFailOpenCase(t, test.prepare)
		})
	}
}

type usagePreparationFailureCase struct {
	name    string
	prepare func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error)
}

func usagePreparationFailureCases() []usagePreparationFailureCase {
	failure := errors.New("usage preparation failed: TOKEN=secret")
	return []usagePreparationFailureCase{
		{name: "OpenSequencer", prepare: func(config usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
			_, err := config.OpenSequencer("desktop-relay")
			return usageRuntime.RelayRealtimeComponents{}, err
		}},
		{name: "PrepareRelayRealtime", prepare: func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
			return usageRuntime.RelayRealtimeComponents{}, failure
		}},
	}
}

func runUsagePreparationFailOpenCase(t *testing.T, prepare func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error)) {
	t.Helper()
	failure := errors.New("sequencer failed: TOKEN=secret")
	fixture := newDesktopCompositionFixture(t)
	deps := fixture.dependencies()
	deps.prepareRelay = prepare
	calls := []string{}
	usage, proxy, err := prepareDesktopUsageServices(desktopUsageBootstrap{
		newUsage: func() (*DesktopUsage, error) {
			return newDesktopUsage(DesktopUsageConfig{OpenSequencer: func(string) (usageRuntime.RelaySequencer, error) {
				return nil, failure
			}}, deps)
		},
		newProxy: func(option bridge.ProxyServiceOption) *bridge.ProxyService {
			if option == nil {
				t.Fatal("partial usage preparation lost the overlay option")
			}
			calls = append(calls, "proxy")
			return new(bridge.ProxyService)
		},
		onPrepareFailure: func(error) { calls = append(calls, "log") },
	})
	if err != nil || usage == nil || usage.Cleanup() != fixture.cleanup || proxy == nil {
		t.Fatalf("fallback usage=%p proxy=%p error=%v", usage, proxy, err)
	}
	service, bindErr := usage.BindUsageService(context.Background(), nil)
	if bindErr != nil || service == nil || usage.UpdaterLifecycle() != fixture.cleanup || usage.RelayHook() != nil {
		t.Fatalf("partial usage service=%p lifecycle=%p hook=%p error=%v", service, usage.UpdaterLifecycle(), usage.RelayHook(), bindErr)
	}
	defer func() { _ = usage.Shutdown(context.Background()) }()
	if !reflect.DeepEqual(calls, []string{"log", "proxy"}) {
		t.Fatalf("fallback calls = %v", calls)
	}
}

func TestDesktopStartsProxyWhenUsageConstructionFails(t *testing.T) {
	calls := []string{}
	usage, proxy, err := prepareDesktopUsageServices(desktopUsageBootstrap{
		newUsage: func() (*DesktopUsage, error) { return nil, errors.New("usage unavailable") },
		newProxy: func(option bridge.ProxyServiceOption) *bridge.ProxyService {
			if option != nil {
				t.Fatal("failed usage construction attached a proxy option")
			}
			calls = append(calls, "proxy")
			return new(bridge.ProxyService)
		},
		onPrepareFailure: func(error) { calls = append(calls, "log") },
	})
	if err != nil || usage != nil || proxy == nil {
		t.Fatalf("fallback usage=%p proxy=%p error=%v", usage, proxy, err)
	}
	if !reflect.DeepEqual(calls, []string{"log", "proxy"}) {
		t.Fatalf("fallback calls = %v", calls)
	}
}
