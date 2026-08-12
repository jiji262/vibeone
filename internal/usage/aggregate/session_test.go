package aggregate_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage/aggregate"
)

func TestMeasureSessionMatchesVibeActiveTurnSemantics(t *testing.T) {
	base := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	events := []aggregate.SessionEvent{
		{At: base.Add(40 * time.Second), Role: aggregate.RoleAssistant},
		{At: base, Role: aggregate.RoleUser},
		{At: base.Add(19 * time.Second), Role: aggregate.RoleAssistant},
		{At: base.Add(30 * time.Second), Role: aggregate.RoleUser},
		{At: base.Add(10 * time.Second), Role: aggregate.RoleAssistant},
		{At: base.Add(50 * time.Second), Role: aggregate.RoleUser},
		{At: base.Add(35 * time.Second), Role: aggregate.RoleAssistant},
	}

	got := aggregate.MeasureSession(events)
	if got.ActiveSeconds != 14 || got.DurationSeconds != 50 {
		t.Fatalf("durations = active %d, wall %d; want active 14, wall 50", got.ActiveSeconds, got.DurationSeconds)
	}
	if got.MessageCount != 7 || got.UserMessageCount != 3 {
		t.Fatalf("counts = messages %d, users %d; want 7, 3", got.MessageCount, got.UserMessageCount)
	}
	if !got.FirstMessageAt.Equal(base) || !got.LastMessageAt.Equal(base.Add(50*time.Second)) {
		t.Fatalf("session bounds = %s..%s", got.FirstMessageAt, got.LastMessageAt)
	}
}

func TestMeasureSessionWithoutAssistantIsSafe(t *testing.T) {
	base := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	got := aggregate.MeasureSession([]aggregate.SessionEvent{
		{At: base.Add(10 * time.Second), Role: aggregate.RoleUser},
		{At: base, Role: aggregate.RoleUser},
	})
	if got.ActiveSeconds != 0 || got.DurationSeconds != 10 || got.MessageCount != 2 || got.UserMessageCount != 2 {
		t.Fatalf("unexpected session measure: %#v", got)
	}
}

func TestMeasureSessionDoesNotMutateEvents(t *testing.T) {
	base := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	events := []aggregate.SessionEvent{{At: base.Add(time.Second), Role: aggregate.RoleAssistant}, {At: base, Role: aggregate.RoleUser}}
	original := append([]aggregate.SessionEvent(nil), events...)
	first := aggregate.MeasureSession(events)
	second := aggregate.MeasureSession(events)
	if !reflect.DeepEqual(events, original) || !reflect.DeepEqual(first, second) {
		t.Fatalf("MeasureSession must preserve input and rebuild deterministically: %#v", events)
	}
}

func TestMeasureSessionIgnoresSystemAndToolForActiveTurns(t *testing.T) {
	base := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	noAssistant := aggregate.MeasureSession([]aggregate.SessionEvent{
		{At: base, Role: aggregate.RoleUser},
		{At: base.Add(5 * time.Second), Role: aggregate.RoleSystem},
		{At: base.Add(10 * time.Second), Role: aggregate.RoleTool},
	})
	if noAssistant.ActiveSeconds != 0 {
		t.Fatalf("system/tool must not begin an active turn: %#v", noAssistant)
	}
	withTool := aggregate.MeasureSession([]aggregate.SessionEvent{
		{At: base, Role: aggregate.RoleUser},
		{At: base.Add(5 * time.Second), Role: aggregate.RoleAssistant},
		{At: base.Add(20 * time.Second), Role: aggregate.RoleTool},
	})
	if withTool.ActiveSeconds != 0 {
		t.Fatalf("tool must not extend a single-assistant active turn: %#v", withTool)
	}
}

func TestMeasureSessionDurationDoesNotOverflowWhenRounded(t *testing.T) {
	got := aggregate.MeasureSession([]aggregate.SessionEvent{
		{At: time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), Role: aggregate.RoleUser},
		{At: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), Role: aggregate.RoleUser},
	})
	want := int64(math.MaxInt64/time.Second) + 1
	if got.DurationSeconds != want {
		t.Fatalf("duration = %d, want %d", got.DurationSeconds, want)
	}
}
