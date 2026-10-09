package pricing

import (
	"encoding/json"
	"math/big"
)

const (
	openAILongContextThreshold      = 272_000
	longContextScopeRequest         = "request"
	longContextStatusActive         = "active"
	multiplierDecimalPlaces         = 2
	multiplierScale                 = 100
	anthropicOneHourWriteMultiplier = 2
)

// communityLongContext 只给 OpenAI 条目换算 272k 高档;Anthropic 的 200k 档一律不用
// (4.6 起官方已取消该溢价,旧模型的高档按基础价算,结果本来就标「近似」)。
func communityLongContext(provider string, fields map[string]json.RawMessage) *LongContextRule {
	if provider != providerOpenAI {
		return nil
	}
	input, ok := tierRatio(fields, fieldInputCost)
	if !ok {
		return nil
	}
	output, ok := tierRatio(fields, fieldOutputCost)
	if !ok || !cacheTierConsistent(fields, input) {
		return nil
	}
	return &LongContextRule{
		Scope: longContextScopeRequest, ThresholdTokens: openAILongContextThreshold,
		InputMultiplier:  decimalText(input, multiplierDecimalPlaces),
		OutputMultiplier: decimalText(output, multiplierDecimalPlaces),
		Status:           longContextStatusActive,
	}
}

// tierRatio 返回 272k 高档与基础价之比;任一缺失、基础价为 0 或比值不干净都不成立。
func tierRatio(fields map[string]json.RawMessage, base string) (*big.Rat, bool) {
	baseRate, highRate := costRate(fields, base), costRate(fields, base+above272kSuffix)
	if baseRate == nil || highRate == nil || baseRate.Sign() == 0 {
		return nil, false
	}
	ratio := new(big.Rat).Quo(highRate, baseRate)
	return ratio, cleanMultiplier(ratio)
}

// cleanMultiplier:官方倍率都是 2、1.5 这类不小于 1、至多两位小数的值;
// 抄写误差造成的 2.00000005 不可信,宁可不带长上下文规则。
func cleanMultiplier(ratio *big.Rat) bool {
	if ratio.Cmp(big.NewRat(1, 1)) < 0 {
		return false
	}
	return new(big.Rat).Mul(ratio, big.NewRat(multiplierScale, 1)).IsInt()
}

// cacheTierConsistent:引擎对缓存读套用输入倍率,社区表给的缓存高档必须与之相同。
func cacheTierConsistent(fields map[string]json.RawMessage, input *big.Rat) bool {
	if costRate(fields, fieldCacheReadCost+above272kSuffix) == nil {
		return true
	}
	ratio, ok := tierRatio(fields, fieldCacheReadCost)
	return ok && ratio.Cmp(input) == 0
}

// anthropicOneHourWrite:原表缺 1h 缓存写价时按官方规则取输入价的 2 倍。
func anthropicOneHourWrite(fields map[string]json.RawMessage, input *big.Rat) *big.Rat {
	if rate := costRate(fields, fieldCacheWrite1h); rate != nil {
		return rate
	}
	return new(big.Rat).Mul(input, big.NewRat(anthropicOneHourWriteMultiplier, 1))
}
