package pricing

import (
	"fmt"
	"math/big"
	"strconv"
)

type priceFactors struct {
	input  *big.Rat
	output *big.Rat
}

type pricedAttempt struct {
	result  Result
	entry   Entry
	attempt Attempt
	factors priceFactors
}

type pricedComponent struct {
	total   *big.Rat
	tokens  *int64
	rawRate *string
	factor  *big.Rat
}

// Estimate computes one attempt without mutating the catalog or older results.
func Estimate(catalog Catalog, attempt Attempt) Result {
	result := Result{CatalogVersion: catalog.Version, Confidence: ConfidenceUnknown, Rule: "model_unpriced"}
	match, found := catalog.LookupEffective(LookupInput{
		Provider: attempt.Provider, BillingSurface: attempt.BillingSurface, Model: attempt.Model,
		Region: attempt.Region, Tier: attempt.Tier, At: attempt.At,
	})
	if !found {
		return result
	}
	entry := match.Entry
	setProvenance(&result, catalog, entry)
	if !hasOfficialRate(entry.Rates) {
		result.Rule = "rate_unavailable"
		return result
	}
	attempt = canonicalizeUsageShape(entry, attempt)
	if !validUsage(attempt) {
		result.Rule = "invalid_token_usage"
		return result
	}
	if !validLongContextDimensions(attempt.Context) {
		result.Rule = "invalid_long_context_dimension"
		return result
	}
	if !requiredUsageKnown(entry, attempt) {
		result.Rule = "canonical_usage_unknown"
		return result
	}
	if !toolUsagePriced(entry.Rates.Tool, attempt.ToolCalls) {
		result.Rule = "rate_unavailable"
		return result
	}
	factors, rule, known := multipliers(entry, attempt.Context)
	result.Rule = rule
	if !known {
		return result
	}
	priced := priceKnownAttempt(pricedAttempt{result: result, entry: entry, attempt: attempt, factors: factors})
	return estimateAssumptions{
		extrapolatedPrice:  match.Extrapolated,
		assumedBaseContext: rule == ruleLongContextAssumedBase,
	}.apply(priced)
}

func priceKnownAttempt(input pricedAttempt) Result {
	if useCacheWriteRange(input.entry, input.attempt) {
		input.result.CostRange = cacheWriteRange(input.entry, input.attempt, input.factors)
		if input.result.CostRange != nil {
			input.result.Confidence = ConfidenceLower
			input.result.Rule = "cache_write_ttl_unknown"
		}
		return input.result
	}
	nano, priced := calculateNano(input.entry, input.attempt.Usage, input.factors)
	if priced {
		nano, priced = addToolFeeNano(nano, input.attempt.ToolCalls, input.entry.Rates.Tool)
	}
	if !priced {
		input.result.Rule = "rate_unavailable"
		return input.result
	}
	input.result.CostNanoUSD = &nano
	micro := roundNanoToMicro(nano)
	input.result.CostMicroUSD = &micro
	input.result.Coverage = true
	input.result.Confidence = ConfidenceExact
	return input.result
}

func setProvenance(result *Result, catalog Catalog, entry Entry) {
	result.PricingSnapshotID = catalog.snapshotID(entry)
	result.CanonicalModel = entry.CanonicalModel
	result.Family = entry.Family
	result.SourceURL = entry.SourceURL
	result.Rule = "base"
}

func hasOfficialRate(rates Rates) bool {
	for _, rate := range ratePointers(rates) {
		if rate != nil {
			return true
		}
	}
	return rates.Tool != nil
}

func validUsage(attempt Attempt) bool {
	if attempt.ToolCalls < 0 {
		return false
	}
	for _, value := range tokenPointers(attempt.Usage) {
		if value != nil && *value < 0 {
			return false
		}
	}
	if attempt.UnclassifiedCacheWriteTokens != nil && *attempt.UnclassifiedCacheWriteTokens < 0 {
		return false
	}
	return !overlapsCacheWrites(attempt.Usage)
}

func overlapsCacheWrites(usage TokenBreakdown) bool {
	if usage.CacheWrite == nil || *usage.CacheWrite == 0 {
		return false
	}
	return positive(usage.CacheWrite5m) || positive(usage.CacheWrite1h)
}

// canonicalizeUsageShape 把「数据源结构性缺失」补成规范值,与「未知量」区分开:
//   - reasoning 输出与非 reasoning 同价,数据源不拆分时缺失即 0——不影响可精确
//     计算的费用(真机曾因此把两万条 anthropic attempts 全判 canonical_usage_unknown)。
//   - anthropic 旧格式只报缓存写总量:总量已知但 TTL 未知,记为未分类,
//     走既有的 5m..1h 区间路径而非拒算。
//   - 缓存写分桶已知而未分类字段缺失:未分类为 0。
func canonicalizeUsageShape(entry Entry, attempt Attempt) Attempt {
	usage := &attempt.Usage
	if usage.OutputNonReasoning != nil && usage.OutputReasoning == nil {
		usage.OutputReasoning = knownInt64(0)
	}
	if entry.Provider != "anthropic" {
		return canonicalizeAbsentCacheWrite(entry, attempt)
	}
	ttlKnown := usage.CacheWrite5m != nil || usage.CacheWrite1h != nil
	if !ttlKnown && usage.CacheWrite != nil && entry.Rates.CacheWrite == nil {
		if attempt.UnclassifiedCacheWriteTokens == nil {
			attempt.UnclassifiedCacheWriteTokens = usage.CacheWrite
		}
		usage.CacheWrite = nil
		ttlKnown = true
	}
	if ttlKnown {
		if usage.CacheWrite5m == nil {
			usage.CacheWrite5m = knownInt64(0)
		}
		if usage.CacheWrite1h == nil {
			usage.CacheWrite1h = knownInt64(0)
		}
		if attempt.UnclassifiedCacheWriteTokens == nil {
			attempt.UnclassifiedCacheWriteTokens = knownInt64(0)
		}
	}
	return attempt
}

// canonicalizeAbsentCacheWrite 把「数据源没有缓存写这个概念」补成 0。
// codex 的 token_count 只报 input/cached_input/output/reasoning,而 gpt-5.6-sol 等
// 条目带 cacheWrite 费率——nil 被当未知量,真机 19,591 条 openai attempt(2.49B token)
// 因此永远无费用。缓存写真发生过一定会被上报,缺失即没写过;只在这次调用确有其它
// 已知分量时才补,免得把「整条 usage 都没解析出来」也伪装成可计价。
func canonicalizeAbsentCacheWrite(entry Entry, attempt Attempt) Attempt {
	usage := &attempt.Usage
	if usage.InputNonCached == nil && usage.CacheRead == nil && usage.OutputNonReasoning == nil {
		return attempt
	}
	if entry.Rates.CacheWrite != nil && usage.CacheWrite == nil &&
		usage.CacheWrite5m == nil && usage.CacheWrite1h == nil {
		usage.CacheWrite = knownInt64(0)
	}
	return attempt
}

func requiredUsageKnown(entry Entry, attempt Attempt) bool {
	usage := attempt.Usage
	pairs := []struct {
		rate   *string
		tokens *int64
	}{
		{entry.Rates.Input, usage.InputNonCached},
		{entry.Rates.CacheRead, usage.CacheRead},
		{entry.Rates.CacheWrite, usage.CacheWrite},
		{entry.Rates.CacheWrite5m, usage.CacheWrite5m},
		{entry.Rates.CacheWrite1h, usage.CacheWrite1h},
		{entry.Rates.Output, usage.OutputNonReasoning},
		{entry.Rates.Output, usage.OutputReasoning},
	}
	for _, pair := range pairs {
		if pair.rate != nil && pair.tokens == nil {
			return false
		}
		if pair.rate == nil && positive(pair.tokens) {
			return false
		}
	}
	return unclassifiedKnown(entry, attempt.UnclassifiedCacheWriteTokens)
}

func unclassifiedKnown(entry Entry, tokens *int64) bool {
	if entry.Provider == "anthropic" {
		return tokens != nil
	}
	return tokens == nil || *tokens == 0
}

func tokenPointers(usage TokenBreakdown) []*int64 {
	return []*int64{
		usage.InputNonCached, usage.CacheRead, usage.CacheWrite,
		usage.CacheWrite5m, usage.CacheWrite1h,
		usage.OutputNonReasoning, usage.OutputReasoning,
	}
}

func positive(value *int64) bool {
	return value != nil && *value > 0
}

func multipliers(entry Entry, dimensions LongContextDimensions) (priceFactors, string, bool) {
	one := big.NewRat(1, 1)
	if entry.LongContext == nil {
		return priceFactors{input: one, output: one}, "base", true
	}
	rule := entry.LongContext
	observed := dimensions.RequestInputTokens
	if rule.Scope == "session" {
		observed = dimensions.SessionInputTokens
	}
	if observed == nil {
		// 规则语义是「超过阈值才乘倍率」,维度未知时假定未超——绝大多数请求本就在
		// 阈值内,而这是预估费用卡:拒算等于把整块功能判死。session 作用域的维度
		// 采集器根本算不出来,拒算就是永久为空,而不是「等数据补齐」。
		return priceFactors{input: one, output: one}, ruleLongContextAssumedBase, true
	}
	if *observed <= rule.ThresholdTokens {
		return priceFactors{input: one, output: one}, "base", true
	}
	if rule.Status != "active" && rule.Status != "published" {
		return priceFactors{}, "long_context_rule_inactive", false
	}
	input, inputErr := parseMultiplier(rule.InputMultiplier)
	output, outputErr := parseMultiplier(rule.OutputMultiplier)
	if inputErr != nil || outputErr != nil {
		return priceFactors{}, "invalid_long_context_rule", false
	}
	name := rule.Scope + "_input_gt_" + strconv.FormatInt(rule.ThresholdTokens, 10)
	return priceFactors{input: input, output: output}, name, true
}

func calculateNano(entry Entry, usage TokenBreakdown, factors priceFactors) (int64, bool) {
	total, ok := calculateNanoRat(entry, usage, factors)
	if !ok {
		return 0, false
	}
	return roundedRatInt64(total)
}

func calculateNanoRat(entry Entry, usage TokenBreakdown, factors priceFactors) (*big.Rat, bool) {
	total := new(big.Rat)
	components := []struct {
		tokens *int64
		rate   *string
		factor *big.Rat
	}{
		{usage.InputNonCached, entry.Rates.Input, factors.input},
		{usage.CacheRead, entry.Rates.CacheRead, factors.input},
		{usage.CacheWrite, entry.Rates.CacheWrite, factors.input},
		{usage.CacheWrite5m, entry.Rates.CacheWrite5m, factors.input},
		{usage.CacheWrite1h, entry.Rates.CacheWrite1h, factors.input},
		{usage.OutputNonReasoning, entry.Rates.Output, factors.output},
		{usage.OutputReasoning, entry.Rates.Output, factors.output},
	}
	for _, component := range components {
		if !addComponent(pricedComponent{
			total: total, tokens: component.tokens, rawRate: component.rate, factor: component.factor,
		}) {
			return nil, false
		}
	}
	return total, true
}

func addComponent(input pricedComponent) bool {
	if input.tokens == nil || *input.tokens == 0 {
		return input.tokens == nil && input.rawRate == nil || input.tokens != nil
	}
	if input.rawRate == nil {
		return false
	}
	rate, err := parseNanoRate(*input.rawRate)
	if err != nil {
		return false
	}
	component := new(big.Rat).SetInt64(*input.tokens)
	component.Mul(component, new(big.Rat).SetInt64(rate))
	component.Mul(component, input.factor)
	input.total.Add(input.total, component)
	return true
}

func parseNanoRate(value string) (int64, error) {
	rate, ok := new(big.Rat).SetString(value)
	if !ok || rate.Sign() < 0 {
		return 0, fmt.Errorf("invalid USD/MTok rate %q", value)
	}
	rate.Mul(rate, big.NewRat(1_000, 1))
	if rate.Denom().Cmp(big.NewInt(1)) != 0 || !rate.Num().IsInt64() {
		return 0, fmt.Errorf("rate %q exceeds nano-USD precision", value)
	}
	return rate.Num().Int64(), nil
}

func parseMultiplier(value string) (*big.Rat, error) {
	multiplier, ok := new(big.Rat).SetString(value)
	if !ok || multiplier.Sign() <= 0 {
		return nil, fmt.Errorf("invalid price multiplier %q", value)
	}
	return multiplier, nil
}

func roundedRatInt64(value *big.Rat) (int64, bool) {
	quotient := new(big.Int)
	remainder := new(big.Int)
	quotient.QuoRem(value.Num(), value.Denom(), remainder)
	doubledRemainder := new(big.Int).Lsh(remainder, 1)
	if doubledRemainder.Cmp(value.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if !quotient.IsInt64() {
		return 0, false
	}
	return quotient.Int64(), true
}

func roundNanoToMicro(nano int64) int64 {
	micro := nano / 1_000
	if nano%1_000 >= 500 {
		micro++
	}
	return micro
}
