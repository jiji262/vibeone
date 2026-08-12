package store

import "cursor/internal/usage"

func mergeTokenUsage(total *usage.TokenUsage, item usage.TokenUsage) {
	mergeToken(&total.InputNonCached, item.InputNonCached)
	mergeToken(&total.InputCacheRead, item.InputCacheRead)
	mergeToken(&total.InputCacheWrite, item.InputCacheWrite)
	mergeToken(&total.InputCacheWrite5m, item.InputCacheWrite5m)
	mergeToken(&total.InputCacheWrite1h, item.InputCacheWrite1h)
	mergeToken(&total.InputCacheWriteUnknown, item.InputCacheWriteUnknown)
	mergeToken(&total.OutputNonReasoning, item.OutputNonReasoning)
	mergeToken(&total.OutputReasoning, item.OutputReasoning)
}

func mergeToken(total **int64, value *int64) {
	if value == nil || *value < 0 {
		return
	}
	if *total == nil {
		*total = usage.Int64(*value)
		return
	}
	**total = saturatingAdd(**total, *value)
}

type rankingKey struct {
	dimension string
	value     string
}

func mergeDashboardKPIs(total *usage.DashboardKPIs, item usage.DashboardKPIs) {
	total.Sessions = saturatingAdd(total.Sessions, item.Sessions)
	total.Requests = saturatingAdd(total.Requests, item.Requests)
	total.Attempts = saturatingAdd(total.Attempts, item.Attempts)
	total.ActiveSeconds = saturatingAdd(total.ActiveSeconds, item.ActiveSeconds)
	total.TotalSeconds = saturatingAdd(total.TotalSeconds, item.TotalSeconds)
	total.TotalMessages = saturatingAdd(total.TotalMessages, item.TotalMessages)
	total.UserMessages = saturatingAdd(total.UserMessages, item.UserMessages)
	total.Errors = saturatingAdd(total.Errors, item.Errors)
	total.Retries = saturatingAdd(total.Retries, item.Retries)
	if item.P95LatencyMillis > total.P95LatencyMillis {
		total.P95LatencyMillis = item.P95LatencyMillis
	}
}
