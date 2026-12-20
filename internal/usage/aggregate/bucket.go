// Package aggregate derives deterministic usage buckets from immutable facts.
package aggregate

import (
	"sort"
	"time"
)

// Options selects the user timezone and rebuild version for bucket derivation.
type Options struct {
	Location *time.Location
	Version  string
}

// TokenUsage contains the mutually exclusive components used only by aggregation.
type TokenUsage struct {
	InputNonCached         *int64 `json:",omitzero"`
	InputCacheRead         *int64 `json:",omitzero"`
	CacheWrite             *int64 `json:",omitzero"`
	InputCacheWrite5m      *int64 `json:",omitzero"`
	InputCacheWrite1h      *int64 `json:",omitzero"`
	InputCacheWriteUnknown *int64 `json:",omitzero"`
	OutputNonReasoning     *int64 `json:",omitzero"`
	OutputReasoning        *int64 `json:",omitzero"`
}

// Fact is the bucketable, already-deduplicated usage evidence for one instant.
type Fact struct {
	Source       string
	Model        string
	Project      string
	Terminal     string
	At           time.Time
	TokenUsage   TokenUsage
	CostMicroUSD *int64
	CostCovered  bool
}

// ComponentCoverage preserves whether one token component was reported.
type ComponentCoverage struct {
	KnownFacts    int64 `json:",omitzero"`
	UnknownFacts  int64 `json:",omitzero"`
	RejectedFacts int64 `json:",omitzero"`
	Overflowed    bool  `json:",omitzero"`
}

// TokenCoverage preserves coverage for every mutually exclusive component.
type TokenCoverage struct {
	InputNonCached         ComponentCoverage `json:",omitzero"`
	InputCacheRead         ComponentCoverage `json:",omitzero"`
	CacheWrite             ComponentCoverage `json:",omitzero"`
	InputCacheWrite5m      ComponentCoverage `json:",omitzero"`
	InputCacheWrite1h      ComponentCoverage `json:",omitzero"`
	InputCacheWriteUnknown ComponentCoverage `json:",omitzero"`
	OutputNonReasoning     ComponentCoverage `json:",omitzero"`
	OutputReasoning        ComponentCoverage `json:",omitzero"`
}

// Complete reports whether every component is known for every contributing fact.
func (coverage TokenCoverage) Complete() bool {
	for _, component := range tokenCoverageParts(coverage) {
		if component.UnknownFacts != 0 || component.RejectedFacts != 0 {
			return false
		}
	}
	return true
}

// CostCoverage preserves which facts contributed a known or unknown cost.
type CostCoverage struct {
	KnownFacts    int64 `json:",omitzero"`
	UnknownFacts  int64 `json:",omitzero"`
	RejectedFacts int64 `json:",omitzero"`
	Overflowed    bool  `json:",omitzero"`
}

// Bucket is a local-time-keyed 30-minute aggregate with UTC storage time.
type Bucket struct {
	Source            string        `json:",omitzero"`
	Model             string        `json:",omitzero"`
	Project           string        `json:",omitzero"`
	Terminal          string        `json:",omitzero"`
	Timezone          string        `json:",omitzero"`
	Version           string        `json:",omitzero"`
	StartAt           time.Time     `json:",omitzero"`
	TokenUsage        TokenUsage    `json:",omitzero"`
	TokenCoverage     TokenCoverage `json:",omitzero"`
	CostMicroUSD      *int64        `json:",omitzero"`
	KnownCostMicroUSD int64         `json:",omitzero"`
	CostCoverage      CostCoverage  `json:",omitzero"`
}

type bucketKey struct {
	source, model, project, terminal, timezone, version string
	start                                               time.Time
}

// BucketStart returns the UTC instant for t's local 00 or 30 minute boundary.
func BucketStart(t time.Time, location *time.Location) time.Time {
	location = resolvedLocation(location)
	local := t.In(location)
	seconds := time.Duration(local.Second())*time.Second + time.Duration(local.Nanosecond())
	minutes := time.Duration(local.Minute()%30) * time.Minute
	candidate := local.Add(-minutes - seconds)
	if sameOffset(candidate, local, location) {
		return candidate.UTC()
	}
	return transitionStart(candidate, local, location)
}

// BuildBuckets groups facts by local half-hour and rebuild version.
func BuildBuckets(facts []Fact, options Options) []Bucket {
	location := resolvedLocation(options.Location)
	buckets := make(map[bucketKey]*Bucket)
	for _, fact := range facts {
		key := newBucketKey(fact, location, options.Version)
		bucket := buckets[key]
		if bucket == nil {
			bucket = newBucket(key)
			buckets[key] = bucket
		}
		addFact(bucket, fact)
	}
	return sortedBuckets(buckets)
}

// TokenTotal sums only the mutually exclusive, known token components.
func TokenTotal(tokens TokenUsage) int64 {
	var total int64
	for _, value := range tokenParts(tokens) {
		if value != nil && *value >= 0 {
			total = saturatedSum(total, *value)
		}
	}
	return total
}

func resolvedLocation(location *time.Location) *time.Location {
	if location == nil {
		return time.UTC
	}
	return location
}

func newBucketKey(fact Fact, location *time.Location, version string) bucketKey {
	return bucketKey{fact.Source, fact.Model, fact.Project, fact.Terminal, location.String(), version, BucketStart(fact.At, location)}
}

func newBucket(key bucketKey) *Bucket {
	return &Bucket{Source: key.source, Model: key.model, Project: key.project, Terminal: key.terminal, Timezone: key.timezone, Version: key.version, StartAt: key.start}
}

func addFact(bucket *Bucket, fact Fact) {
	addTokens(&bucket.TokenUsage, &bucket.TokenCoverage, fact.TokenUsage)
	addCost(bucket, fact.CostMicroUSD, fact.CostCovered)
}

func addTokens(total *TokenUsage, coverage *TokenCoverage, fact TokenUsage) {
	addToken(&total.InputNonCached, &coverage.InputNonCached, fact.InputNonCached)
	addToken(&total.InputCacheRead, &coverage.InputCacheRead, fact.InputCacheRead)
	addToken(&total.CacheWrite, &coverage.CacheWrite, fact.CacheWrite)
	addToken(&total.InputCacheWrite5m, &coverage.InputCacheWrite5m, fact.InputCacheWrite5m)
	addToken(&total.InputCacheWrite1h, &coverage.InputCacheWrite1h, fact.InputCacheWrite1h)
	addToken(&total.InputCacheWriteUnknown, &coverage.InputCacheWriteUnknown, fact.InputCacheWriteUnknown)
	addToken(&total.OutputNonReasoning, &coverage.OutputNonReasoning, fact.OutputNonReasoning)
	addToken(&total.OutputReasoning, &coverage.OutputReasoning, fact.OutputReasoning)
}

func addToken(total **int64, coverage *ComponentCoverage, value *int64) {
	if value == nil {
		coverage.UnknownFacts++
		return
	}
	if *value < 0 {
		coverage.RejectedFacts++
		return
	}
	coverage.KnownFacts++
	if *total == nil {
		*total = int64Pointer(0)
	}
	if **total > maxInt64-*value {
		**total = maxInt64
		coverage.Overflowed = true
		return
	}
	**total += *value
}

func sortedBuckets(grouped map[bucketKey]*Bucket) []Bucket {
	keys := make([]bucketKey, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return lessKey(keys[i], keys[j]) })
	result := make([]Bucket, 0, len(keys))
	for _, key := range keys {
		bucket := *grouped[key]
		if bucket.CostCoverage.UnknownFacts == 0 && bucket.CostCoverage.RejectedFacts == 0 {
			bucket.CostMicroUSD = int64Pointer(bucket.KnownCostMicroUSD)
		}
		result = append(result, bucket)
	}
	return result
}

func lessKey(left, right bucketKey) bool {
	if !left.start.Equal(right.start) {
		return left.start.Before(right.start)
	}
	leftParts := [...]string{left.source, left.model, left.project, left.terminal, left.timezone, left.version}
	rightParts := [...]string{right.source, right.model, right.project, right.terminal, right.timezone, right.version}
	for index, leftPart := range leftParts {
		if leftPart != rightParts[index] {
			return leftPart < rightParts[index]
		}
	}
	return false
}

func tokenParts(tokens TokenUsage) [8]*int64 {
	return [8]*int64{tokens.InputNonCached, tokens.InputCacheRead, tokens.CacheWrite, tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown, tokens.OutputNonReasoning, tokens.OutputReasoning}
}

func tokenCoverageParts(coverage TokenCoverage) [8]ComponentCoverage {
	return [8]ComponentCoverage{coverage.InputNonCached, coverage.InputCacheRead, coverage.CacheWrite, coverage.InputCacheWrite5m, coverage.InputCacheWrite1h, coverage.InputCacheWriteUnknown, coverage.OutputNonReasoning, coverage.OutputReasoning}
}

const maxInt64 = int64(^uint64(0) >> 1)

func sameOffset(left, right time.Time, location *time.Location) bool {
	_, leftOffset := left.In(location).Zone()
	_, rightOffset := right.In(location).Zone()
	return leftOffset == rightOffset
}

func transitionStart(before, after time.Time, location *time.Location) time.Time {
	for after.Sub(before) > time.Nanosecond {
		middle := before.Add(after.Sub(before) / 2)
		if sameOffset(middle, after, location) {
			after = middle
		} else {
			before = middle
		}
	}
	return after.UTC()
}

func addCost(bucket *Bucket, cost *int64, covered bool) {
	if !covered || cost == nil {
		bucket.CostCoverage.UnknownFacts++
		return
	}
	if *cost < 0 {
		bucket.CostCoverage.RejectedFacts++
		return
	}
	bucket.CostCoverage.KnownFacts++
	if bucket.KnownCostMicroUSD > maxInt64-*cost {
		bucket.KnownCostMicroUSD = maxInt64
		bucket.CostCoverage.Overflowed = true
		return
	}
	bucket.KnownCostMicroUSD += *cost
}

func saturatedSum(total, value int64) int64 {
	if total > maxInt64-value {
		return maxInt64
	}
	return total + value
}

func int64Pointer(value int64) *int64 { return &value }
