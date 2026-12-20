package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 列出已定价行引用的 (快照, 原始模型名);同一快照下按别名定价的模型与按原名定价的模型各占一行,
// 未定价行不出现。
func TestListPricedSnapshotModelsGroupsCoveredRows(t *testing.T) {
	db := seedSnapshotModelFixture(t)
	models, err := db.ListPricedSnapshotModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []usage.SnapshotModel{
		{SnapshotID: repriceFixtureSnapshot, Model: "claude-opus"},
		{SnapshotID: repriceFixtureSnapshot, Model: "claude-opus-next"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("snapshot models = %#v, want %#v", models, want)
	}
}

// 按 (快照, 模型名) 选行只选中该模型的行;同一快照下的其它模型不动。
func TestListRepriceCandidatesSelectsSnapshotModels(t *testing.T) {
	db := seedSnapshotModelFixture(t)
	selector := usage.RepriceSelector{SnapshotModels: []usage.SnapshotModel{
		{SnapshotID: repriceFixtureSnapshot, Model: "claude-opus-next"},
		{SnapshotID: "sha256:other", Model: "claude-opus"},
	}}
	page, err := db.ListRepriceCandidates(context.Background(), selector, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := repriceCandidateIDs(page); !reflect.DeepEqual(got, []string{"attempt-b"}) {
		t.Fatalf("candidates = %v, want [attempt-b]", got)
	}
}

// seedSnapshotModelFixture:attempt-a 与 attempt-b 引用同一快照,b 的模型名换成 claude-opus-next
// (模拟经用户别名定价);attempt-c 引用同一快照但未定价。
func seedSnapshotModelFixture(t *testing.T) *Store {
	t.Helper()
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	for index, suffix := range []string{"a", "b", "c"} {
		ingestRepriceFixture(t, db, at.Add(time.Duration(index)*time.Hour), suffix)
	}
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	priceFixtureAttempt(t, db, "attempt-b", repriceFixtureSnapshot)
	renamed := editStoredAttempt(db, "attempt-b", func(item *usage.NetworkAttempt) { item.Model = "claude-opus-next" })
	// 未定价但带快照(估不出精确价时也会记快照)的行不算「已定价」。
	uncovered := editStoredAttempt(db, "attempt-c", func(item *usage.NetworkAttempt) {
		item.Model, item.PricingSnapshotID = "claude-opus-uncovered", repriceFixtureSnapshot
	})
	if err := errors.Join(renamed, uncovered); err != nil {
		t.Fatal(err)
	}
	return db
}
