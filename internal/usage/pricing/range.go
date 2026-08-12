package pricing

import "math/big"

func useCacheWriteRange(entry Entry, attempt Attempt) bool {
	return entry.Provider == "anthropic" && positive(attempt.UnclassifiedCacheWriteTokens)
}

func cacheWriteRange(entry Entry, attempt Attempt, factors priceFactors) *CostRange {
	base, ok := calculateNanoRat(entry, attempt.Usage, factors)
	if !ok || entry.Rates.CacheWrite5m == nil || entry.Rates.CacheWrite1h == nil {
		return nil
	}
	toolFee, ok := toolFeeRat(attempt.ToolCalls, entry.Rates.Tool)
	if !ok {
		return nil
	}
	base.Add(base, toolFee)
	tokens := *attempt.UnclassifiedCacheWriteTokens
	write5m, ok5m := unknownWriteRat(tokens, *entry.Rates.CacheWrite5m, factors.input)
	write1h, ok1h := unknownWriteRat(tokens, *entry.Rates.CacheWrite1h, factors.input)
	if !ok5m || !ok1h {
		return nil
	}
	minimum, maximum := write5m, write1h
	if minimum.Cmp(maximum) > 0 {
		minimum, maximum = maximum, minimum
	}
	minimum = new(big.Rat).Add(base, minimum)
	maximum = new(big.Rat).Add(base, maximum)
	return boundedCostRange(minimum, maximum)
}

func unknownWriteRat(tokens int64, rawRate string, multiplier *big.Rat) (*big.Rat, bool) {
	rate, err := parseNanoRate(rawRate)
	if err != nil {
		return nil, false
	}
	value := new(big.Rat).SetInt64(tokens)
	value.Mul(value, new(big.Rat).SetInt64(rate))
	value.Mul(value, multiplier)
	return value, true
}

func boundedCostRange(minimum, maximum *big.Rat) *CostRange {
	minNano, minOK := roundedRatInt64(minimum)
	maxNano, maxOK := roundedRatInt64(maximum)
	if !minOK || !maxOK || minNano < 0 || maxNano < minNano {
		return nil
	}
	return &CostRange{
		MinMicroUSD: roundNanoToMicro(minNano), MaxMicroUSD: roundNanoToMicro(maxNano),
		MinNanoUSD: minNano, MaxNanoUSD: maxNano,
	}
}
