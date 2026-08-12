package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"cursor/internal/usage/agent"
)

func TestDispatchUsageModeRunsExactlyOneHeadlessHandler(t *testing.T) {
	flags := []string{
		agent.UsageAgentRunArgument,
		agent.UsageAgentInstallArgument,
		agent.UsageAgentUninstallArgument,
	}
	for index, flag := range flags {
		calls := [3]int{}
		handlers := usageModeHandlers{
			runAgent: func(context.Context) error { calls[0]++; return nil },
			install:  func(context.Context) error { calls[1]++; return nil },
			uninstall: func(context.Context) error {
				calls[2]++
				return nil
			},
		}
		handled, err := dispatchUsageMode(context.Background(), []string{flag}, handlers)
		if err != nil || !handled {
			t.Fatalf("dispatch %q handled=%v error=%v", flag, handled, err)
		}
		if calls[index] != 1 || calls[0]+calls[1]+calls[2] != 1 {
			t.Fatalf("dispatch %q calls=%v", flag, calls)
		}
	}
}

func TestDispatchUsageModeLeavesDesktopArgumentsUntouched(t *testing.T) {
	handled, err := dispatchUsageMode(context.Background(), []string{"--open", "file"}, usageModeHandlers{})
	if err != nil || handled {
		t.Fatalf("desktop args handled=%v error=%v", handled, err)
	}
}

func TestDispatchUsageModeRejectsAmbiguousArgumentsAndPropagatesError(t *testing.T) {
	sentinel := errors.New("agent failed")
	handlers := usageModeHandlers{runAgent: func(context.Context) error { return sentinel }}
	if handled, err := dispatchUsageMode(context.Background(), []string{agent.UsageAgentRunArgument}, handlers); !handled || !errors.Is(err, sentinel) {
		t.Fatalf("handler error handled=%v error=%v", handled, err)
	}
	for _, args := range [][]string{
		{agent.UsageAgentRunArgument, "extra"},
		{agent.UsageAgentRunArgument, agent.UsageAgentInstallArgument},
	} {
		if handled, err := dispatchUsageMode(context.Background(), args, handlers); !handled || err == nil {
			t.Fatalf("ambiguous args=%v handled=%v error=%v", args, handled, err)
		}
	}
}

func TestUsageModeHandlersPersistExplicitIntent(t *testing.T) {
	calls := []string{}
	handlers := newUsageModeHandlers(usageModeDependencies{
		runAgent: func(context.Context) error { calls = append(calls, "run"); return nil },
		installAgent: func(context.Context) error {
			calls = append(calls, "install:true")
			return nil
		},
		setEnabled: func(_ context.Context, enabled bool) error {
			calls = append(calls, map[bool]string{false: "uninstall:false", true: "uninstall:true"}[enabled])
			return nil
		},
	})
	for _, flag := range []string{agent.UsageAgentInstallArgument, agent.UsageAgentUninstallArgument} {
		if handled, err := dispatchUsageMode(context.Background(), []string{flag}, handlers); err != nil || !handled {
			t.Fatalf("dispatch %q handled=%v error=%v", flag, handled, err)
		}
	}
	want := []string{"install:true", "uninstall:false"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("intent calls = %v, want %v", calls, want)
	}
}
