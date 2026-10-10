package store

import (
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type costSourceFact struct {
	id     string
	offset time.Duration
	cost   int64
	source pricing.CostSource
}

// costSourceFacts 是重算与近似统计共用的四条调用:精选 100、社区 40 与 7(落在两个
// 30 分钟桶)、未定价一条。精选那条引用 pricingSnapshotFact,供按快照选行。
var costSourceFacts = []costSourceFact{
	{"exact", 5 * time.Minute, 100, pricing.CostSourceCatalog},
	{"approx-a", 10 * time.Minute, 40, pricing.CostSourceCommunity},
	{"approx-b", 35 * time.Minute, 7, pricing.CostSourceCommunity},
	{"unpriced", 65 * time.Minute, 0, pricing.CostSourceNone},
}

func seedCostSourceFacts(t *testing.T, db *Store) {
	t.Helper()
	start := latencyFilter().FromUTC
	var requests []usage.LogicalRequest
	var attempts []usage.NetworkAttempt
	for _, fact := range costSourceFacts {
		requests, attempts = appendLatencyFact(requests, attempts, latencyFact{fact.id, start.Add(fact.offset),
			100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, fact.cost})
		last := &attempts[len(attempts)-1]
		last.CostSource = string(fact.source)
		if fact.source == pricing.CostSourceNone {
			last.CostMicroUSD, last.CostCovered = nil, false
		}
	}
	snapshot := pricingSnapshotFact()
	attempts[0].PricingSnapshotID = snapshot.ID
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts,
		PricingSnapshots: []usage.PricingSnapshot{snapshot}})
}
