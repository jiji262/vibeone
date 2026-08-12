package otel

import (
	"strings"
	"testing"
)

func TestExporterSnapshotIDIsOpaqueVersionedAndStrict(t *testing.T) {
	raw := make([]byte, exporterSnapshotIDBytes)
	id, err := ExporterSnapshotIDFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(id); got != "snap1_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("snapshot ID vector = %q", got)
	}
	parsed, err := ParseExporterSnapshotID(string(id))
	if err != nil || parsed != id {
		t.Fatalf("parse snapshot ID = %q/%v", parsed, err)
	}
	for _, invalid := range []string{"", "snap2_" + strings.Repeat("A", 43), "snap1_short", string(id) + "="} {
		if _, err := ParseExporterSnapshotID(invalid); err == nil {
			t.Fatalf("invalid snapshot ID accepted: %q", invalid)
		}
	}
}

func TestPlannerUsesInjectedOpaqueSnapshotID(t *testing.T) {
	id, err := NewExporterSnapshotID()
	if err != nil {
		t.Fatal(err)
	}
	planner := NewFanoutPlanner(OriginalExporterSnapshot{}, nil, FanoutPlannerOptions{SnapshotID: id})
	if planner.ExporterSnapshotID() != id || planner.SnapshotID() != string(id) {
		t.Fatalf("planner snapshot ID = %q/%q", planner.ExporterSnapshotID(), planner.SnapshotID())
	}
	other, err := NewExporterSnapshotID()
	if err != nil || other == id {
		t.Fatalf("random snapshot IDs = %q/%q err=%v", id, other, err)
	}
}
