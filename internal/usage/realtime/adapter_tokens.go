package realtime

import (
	"strconv"
	"strings"

	"cursor/internal/usage"
)

func (target *rankedTokens) merge(value usage.TokenUsage, rank evidenceRank) {
	target.input.merge(value.InputNonCached, rank)
	target.read.merge(value.InputCacheRead, rank)
	target.write.merge(value.InputCacheWrite, rank)
	target.write5m.merge(value.InputCacheWrite5m, rank)
	target.write1h.merge(value.InputCacheWrite1h, rank)
	target.writeUnknown.merge(value.InputCacheWriteUnknown, rank)
	target.output.merge(value.OutputNonReasoning, rank)
	target.reasoning.merge(value.OutputReasoning, rank)
}

func (target *rankedTokens) mergeRanked(value rankedTokens) {
	mergeRankedInt(&target.input, value.input)
	mergeRankedInt(&target.read, value.read)
	mergeRankedInt(&target.write, value.write)
	mergeRankedInt(&target.write5m, value.write5m)
	mergeRankedInt(&target.write1h, value.write1h)
	mergeRankedInt(&target.writeUnknown, value.writeUnknown)
	mergeRankedInt(&target.output, value.output)
	mergeRankedInt(&target.reasoning, value.reasoning)
}

func mergeRankedInt(target *rankedInt, value rankedInt) {
	if value.known {
		target.merge(&value.value, value.rank)
	}
}

func (tokens rankedTokens) value() usage.TokenUsage {
	result := usage.TokenUsage{
		InputNonCached: tokens.input.pointer(), InputCacheRead: tokens.read.pointer(),
		OutputNonReasoning: tokens.output.pointer(), OutputReasoning: tokens.reasoning.pointer(),
	}
	genericRank, ttlRank := tokens.write.knownRank(), bestRank(tokens.write5m, tokens.write1h, tokens.writeUnknown)
	if genericRank != nil && (ttlRank == nil || genericRank.betterThan(*ttlRank)) {
		result.InputCacheWrite = tokens.write.pointer()
		return result
	}
	result.InputCacheWrite5m = tokens.write5m.pointer()
	result.InputCacheWrite1h = tokens.write1h.pointer()
	result.InputCacheWriteUnknown = tokens.writeUnknown.pointer()
	return result
}

func bestRank(values ...rankedInt) *evidenceRank {
	var result *evidenceRank
	for _, value := range values {
		if !value.known || (result != nil && !value.rank.betterThan(*result)) {
			continue
		}
		copy := value.rank
		result = &copy
	}
	return result
}

func (value rankedInt) pointer() *int64 {
	if !value.known {
		return nil
	}
	result := value.value
	return &result
}

func (value rankedInt) knownRank() *evidenceRank {
	if !value.known {
		return nil
	}
	result := value.rank
	return &result
}

func stableAttemptNumber(id string) int {
	const marker = ":attempt:"
	index := strings.LastIndex(id, marker)
	if index < 0 {
		return 1
	}
	value, err := strconv.ParseUint(id[index+len(marker):], 10, 31)
	if err != nil || value == 0 {
		return 1
	}
	return int(value)
}
