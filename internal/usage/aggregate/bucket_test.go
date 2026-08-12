package aggregate_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage/aggregate"
)

func TestBucketStartUsesLocalWallClockBoundaries(t *testing.T) {
	kathmandu, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		at   time.Time
		loc  *time.Location
		want time.Time
	}{
		{"before half", time.Date(2026, 8, 9, 12, 29, 59, 0, time.UTC), time.UTC, time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)},
		{"at half", time.Date(2026, 8, 9, 12, 30, 0, 0, time.UTC), time.UTC, time.Date(2026, 8, 9, 12, 30, 0, 0, time.UTC)},
		{"forty five minute offset", time.Date(2026, 8, 9, 12, 44, 1, 0, kathmandu), kathmandu, time.Date(2026, 8, 9, 6, 45, 0, 0, time.UTC)},
		{"dst fall back", time.Date(2026, 11, 1, 6, 45, 0, 0, time.UTC), newYork, time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := aggregate.BucketStart(tt.at, tt.loc); !got.Equal(tt.want) || got.Location() != time.UTC {
				t.Fatalf("BucketStart() = %s (%s), want %s UTC", got, got.Location(), tt.want)
			}
		})
	}
}

func TestBuildBucketsSumsMutuallyExclusiveTokenComponents(t *testing.T) {
	facts := []aggregate.Fact{
		{Source: "claude", Model: "opus", Project: "app", Terminal: "host-a", At: time.Date(2026, 8, 9, 12, 29, 59, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(12), InputCacheRead: int64Ptr(5), OutputNonReasoning: int64Ptr(10)}},
		{Source: "claude", Model: "opus", Project: "app", Terminal: "host-a", At: time.Date(2026, 8, 9, 12, 20, 0, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputCacheWrite5m: int64Ptr(2), InputCacheWrite1h: int64Ptr(1), InputCacheWriteUnknown: int64Ptr(1), OutputReasoning: int64Ptr(2)}},
	}

	buckets := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v1"})
	if len(buckets) != 1 {
		t.Fatalf("bucket count = %d, want 1", len(buckets))
	}
	bucket := buckets[0]
	if got := aggregate.TokenTotal(bucket.TokenUsage); got != 33 {
		t.Fatalf("token total = %d, want 33", got)
	}
	if *bucket.TokenUsage.InputNonCached != 12 || *bucket.TokenUsage.InputCacheRead != 5 || *bucket.TokenUsage.InputCacheWrite5m != 2 || *bucket.TokenUsage.InputCacheWrite1h != 1 || *bucket.TokenUsage.InputCacheWriteUnknown != 1 || *bucket.TokenUsage.OutputNonReasoning != 10 || *bucket.TokenUsage.OutputReasoning != 2 {
		t.Fatalf("token components were not kept mutually exclusive: %#v", bucket.TokenUsage)
	}
	if bucket.Timezone != "UTC" || bucket.Version != "v1" || bucket.StartAt.Location() != time.UTC {
		t.Fatalf("bucket key must retain UTC timezone and start: %#v", bucket)
	}
}

func TestBuildBucketsKeepsPartialCostCoverageNullable(t *testing.T) {
	facts := []aggregate.Fact{
		{Source: "relay", At: time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC), CostMicroUSD: int64Ptr(100), CostCovered: true},
		{Source: "relay", At: time.Date(2026, 8, 9, 12, 1, 0, 0, time.UTC)},
	}
	bucket := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if bucket.CostMicroUSD != nil {
		t.Fatalf("partial cost must be nullable, got %d", *bucket.CostMicroUSD)
	}
	if bucket.KnownCostMicroUSD != 100 || bucket.CostCoverage != (aggregate.CostCoverage{KnownFacts: 1, UnknownFacts: 1}) {
		t.Fatalf("cost coverage = %#v, known cost = %d", bucket.CostCoverage, bucket.KnownCostMicroUSD)
	}
}

func TestBuildBucketsIsIdempotentAndDoesNotMutateFacts(t *testing.T) {
	facts := []aggregate.Fact{{Source: "codex", Model: "gpt", Project: "repo", Terminal: "tty", At: time.Date(2026, 8, 9, 12, 29, 59, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(7)}}}
	original := append([]aggregate.Fact(nil), facts...)
	options := aggregate.Options{Location: time.UTC, Version: "v1"}
	first := aggregate.BuildBuckets(facts, options)
	second := aggregate.BuildBuckets(facts, options)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("rebuild results differ:\nfirst=%#v\nsecond=%#v", first, second)
	}
	if !reflect.DeepEqual(facts, original) {
		t.Fatalf("BuildBuckets mutated input facts: %#v", facts)
	}
}

func TestBuildBucketsSortsEqualTimeKeysDeterministically(t *testing.T) {
	at := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	buckets := aggregate.BuildBuckets([]aggregate.Fact{
		{Source: "relay", Model: "z-model", At: at},
		{Source: "relay", Model: "a-model", At: at},
	}, aggregate.Options{Location: time.UTC, Version: "v1"})
	if buckets[0].Model != "a-model" || buckets[1].Model != "z-model" {
		t.Fatalf("models = %q, %q; want a-model, z-model", buckets[0].Model, buckets[1].Model)
	}
}

func TestBuildBucketsDoesNotMixAggregationVersions(t *testing.T) {
	facts := []aggregate.Fact{{Source: "relay", At: time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(3)}}}
	v1 := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	v2 := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v2"})[0]
	if v1.Version != "v1" || v2.Version != "v2" || reflect.DeepEqual(v1, v2) {
		t.Fatalf("versions must produce distinct bucket identities: %#v %#v", v1, v2)
	}
}

func TestBuildBucketsMarksPartialTokenComponentCoverage(t *testing.T) {
	facts := []aggregate.Fact{
		{Source: "relay", At: time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(10), InputCacheWrite5m: int64Ptr(3)}},
		{Source: "relay", At: time.Date(2026, 8, 9, 12, 1, 0, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputCacheWrite5m: int64Ptr(4)}},
	}
	bucket := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if *bucket.TokenUsage.InputNonCached != 10 || bucket.TokenCoverage.InputNonCached != (aggregate.ComponentCoverage{KnownFacts: 1, UnknownFacts: 1}) {
		t.Fatalf("input non-cached coverage = %#v, tokens = %#v", bucket.TokenCoverage, bucket.TokenUsage)
	}
	if bucket.TokenCoverage.Complete() {
		t.Fatalf("one missing token component must keep the bucket partial: %#v", bucket.TokenCoverage)
	}
}

func TestBuildBucketsAggregatesGenericCacheWriteSeparately(t *testing.T) {
	at := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	bucket := aggregate.BuildBuckets([]aggregate.Fact{
		{Source: "codex", At: at, TokenUsage: aggregate.TokenUsage{CacheWrite: int64Ptr(3), InputCacheWrite5m: int64Ptr(2)}},
		{Source: "codex", At: at.Add(time.Minute), TokenUsage: aggregate.TokenUsage{CacheWrite: int64Ptr(4), InputCacheWrite5m: int64Ptr(5)}},
	}, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if *bucket.TokenUsage.CacheWrite != 7 || *bucket.TokenUsage.InputCacheWrite5m != 7 {
		t.Fatalf("cache-write components must remain separate: %#v", bucket.TokenUsage)
	}
	if bucket.TokenCoverage.CacheWrite != (aggregate.ComponentCoverage{KnownFacts: 2}) {
		t.Fatalf("generic cache-write coverage = %#v", bucket.TokenCoverage.CacheWrite)
	}
}

func TestBucketStartKeepsChathamTransitionSidesSeparate(t *testing.T) {
	chatham, err := time.LoadLocation("Pacific/Chatham")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		before     time.Time
		after      time.Time
		beforeWant time.Time
		afterWant  time.Time
	}{
		{"spring gap", time.Date(2026, 9, 26, 13, 59, 59, 0, time.UTC), time.Date(2026, 9, 26, 14, 0, 0, 0, time.UTC), time.Date(2026, 9, 26, 13, 45, 0, 0, time.UTC), time.Date(2026, 9, 26, 14, 0, 0, 0, time.UTC)},
		{"fall fold", time.Date(2026, 4, 4, 13, 59, 59, 0, time.UTC), time.Date(2026, 4, 4, 14, 0, 0, 0, time.UTC), time.Date(2026, 4, 4, 13, 45, 0, 0, time.UTC), time.Date(2026, 4, 4, 14, 0, 0, 0, time.UTC)},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			before := aggregate.BucketStart(tt.before, chatham)
			after := aggregate.BucketStart(tt.after, chatham)
			if before.Equal(after) || !before.Equal(tt.beforeWant) || !after.Equal(tt.afterWant) {
				t.Fatalf("transition buckets = %s, %s; want %s, %s", before, after, tt.beforeWant, tt.afterWant)
			}
		})
	}
}

func TestBuildBucketsRejectsNegativeAndSaturatesOverflow(t *testing.T) {
	at := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	bucket := aggregate.BuildBuckets([]aggregate.Fact{
		{Source: "relay", At: at, TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(math.MaxInt64), CacheWrite: int64Ptr(-3)}, CostMicroUSD: int64Ptr(math.MaxInt64), CostCovered: true},
		{Source: "relay", At: at, TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(1)}, CostMicroUSD: int64Ptr(1), CostCovered: true},
		{Source: "relay", At: at, CostMicroUSD: int64Ptr(-1), CostCovered: true},
	}, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if *bucket.TokenUsage.InputNonCached != math.MaxInt64 || !bucket.TokenCoverage.InputNonCached.Overflowed {
		t.Fatalf("token overflow must saturate with diagnostics: %#v", bucket.TokenCoverage.InputNonCached)
	}
	if bucket.TokenUsage.CacheWrite != nil || bucket.TokenCoverage.CacheWrite.RejectedFacts != 1 {
		t.Fatalf("negative token must be rejected: %#v %#v", bucket.TokenUsage, bucket.TokenCoverage.CacheWrite)
	}
	if bucket.CostMicroUSD != nil || bucket.KnownCostMicroUSD != math.MaxInt64 || !bucket.CostCoverage.Overflowed || bucket.CostCoverage.RejectedFacts != 1 {
		t.Fatalf("cost handling must be saturating and diagnostic: %#v", bucket)
	}
	cleanCost := aggregate.BuildBuckets([]aggregate.Fact{
		{Source: "relay", At: at, CostMicroUSD: int64Ptr(math.MaxInt64), CostCovered: true},
		{Source: "relay", At: at, CostMicroUSD: int64Ptr(1), CostCovered: true},
	}, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if cleanCost.CostMicroUSD == nil || *cleanCost.CostMicroUSD != math.MaxInt64 || !cleanCost.CostCoverage.Overflowed {
		t.Fatalf("covered cost overflow must saturate: %#v", cleanCost)
	}
	if got := aggregate.TokenTotal(aggregate.TokenUsage{InputNonCached: int64Ptr(math.MaxInt64), CacheWrite: int64Ptr(1)}); got != math.MaxInt64 {
		t.Fatalf("token total overflow = %d, want MaxInt64", got)
	}
}

func TestBuildBucketsDoesNotAliasNestedTokenPointers(t *testing.T) {
	facts := []aggregate.Fact{{Source: "relay", At: time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC), TokenUsage: aggregate.TokenUsage{InputNonCached: int64Ptr(7)}}}
	original := deepCopyFacts(facts)
	bucket := aggregate.BuildBuckets(facts, aggregate.Options{Location: time.UTC, Version: "v1"})[0]
	if !reflect.DeepEqual(facts, original) {
		t.Fatalf("BuildBuckets mutated nested input pointers: input=%#v original=%#v", facts, original)
	}
	*bucket.TokenUsage.InputNonCached = 99
	*facts[0].TokenUsage.InputNonCached = 11
	if *original[0].TokenUsage.InputNonCached != 7 || *facts[0].TokenUsage.InputNonCached != 11 || *bucket.TokenUsage.InputNonCached != 99 {
		t.Fatalf("nested token pointers were aliased: input=%#v output=%#v", facts, bucket)
	}
}

func int64Ptr(value int64) *int64 { return &value }

func deepCopyFacts(facts []aggregate.Fact) []aggregate.Fact {
	copyFacts := append([]aggregate.Fact(nil), facts...)
	for index := range copyFacts {
		copyFacts[index].TokenUsage = deepCopyTokens(copyFacts[index].TokenUsage)
	}
	return copyFacts
}

func deepCopyTokens(tokens aggregate.TokenUsage) aggregate.TokenUsage {
	copyToken := func(value *int64) *int64 {
		if value == nil {
			return nil
		}
		return int64Ptr(*value)
	}
	return aggregate.TokenUsage{
		InputNonCached: copyToken(tokens.InputNonCached), InputCacheRead: copyToken(tokens.InputCacheRead), CacheWrite: copyToken(tokens.CacheWrite), InputCacheWrite5m: copyToken(tokens.InputCacheWrite5m), InputCacheWrite1h: copyToken(tokens.InputCacheWrite1h), InputCacheWriteUnknown: copyToken(tokens.InputCacheWriteUnknown), OutputNonReasoning: copyToken(tokens.OutputNonReasoning), OutputReasoning: copyToken(tokens.OutputReasoning),
	}
}
