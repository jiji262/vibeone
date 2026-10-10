package pricing

import (
	"encoding/json"
	"math/big"
	"strings"
	"time"
)

const (
	communitySampleSpecKey  = "sample_spec"
	communityBillingSurface = "api"
	communityRegion         = "global"
	communityTier           = "default"
	communityCurrency       = "USD"
	communityUnit           = "USD/MTok"
	communityToolUnit       = "USD/call"
	providerAnthropic       = "anthropic"
	providerOpenAI          = "openai"

	fieldProvider       = "litellm_provider"
	fieldMode           = "mode"
	fieldInputCost      = "input_cost_per_token"
	fieldOutputCost     = "output_cost_per_token"
	fieldCacheReadCost  = "cache_read_input_token_cost"
	fieldCacheWriteCost = "cache_creation_input_token_cost"
	fieldCacheWrite1h   = "cache_creation_input_token_cost_above_1hr"
	above272kSuffix     = "_above_272k_tokens"
)

type communityVerdict int

const (
	communityOutOfScope communityVerdict = iota
	communityDropped
	communityUsable
)

var (
	communityProviders = map[string]bool{providerAnthropic: true, providerOpenAI: true}
	communityModes     = map[string]bool{"chat": true, "responses": true}
	// communityCostFields 是映射会读到的全部价格字段;任一出现但非法,整条丢弃。
	communityCostFields = []string{
		fieldInputCost, fieldOutputCost, fieldCacheReadCost, fieldCacheWriteCost, fieldCacheWrite1h,
		fieldInputCost + above272kSuffix, fieldOutputCost + above272kSuffix, fieldCacheReadCost + above272kSuffix,
	}
)

// perTokenRates 是原表的「美元/token」原值,换算前保持精确有理数。
type perTokenRates struct {
	input, output, cacheRead, cacheWrite, cacheWrite5m, cacheWrite1h *big.Rat
}

// parseCommunityEntry 判定一条原表记录:范围外(不计数)、范围内但非法(丢弃)、可用。
func parseCommunityEntry(model string, value json.RawMessage) (Entry, communityVerdict) {
	if !communityModelKey(model) {
		return Entry{}, communityOutOfScope
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(value, &fields); err != nil || fields == nil {
		return Entry{}, communityOutOfScope
	}
	provider := stringField(fields, fieldProvider)
	if !communityProviders[provider] || !communityModes[stringField(fields, fieldMode)] {
		return Entry{}, communityOutOfScope
	}
	entry, ok := mapCommunityEntry(provider, model, fields)
	if !ok {
		return Entry{}, communityDropped
	}
	return entry, communityUsable
}

// communityModelKey 只收不带前缀的原生模型名:带 / 的 key 是其他渠道的路由写法。
func communityModelKey(model string) bool {
	return model != "" && model != communitySampleSpecKey &&
		!strings.Contains(model, "/") && NormalizeModelID(model) == model
}

func stringField(fields map[string]json.RawMessage, name string) string {
	var value string
	if err := json.Unmarshal(fields[name], &value); err != nil {
		return ""
	}
	return value
}

func mapCommunityEntry(provider, model string, fields map[string]json.RawMessage) (Entry, bool) {
	if hasInvalidCost(fields) || costRate(fields, fieldInputCost) == nil || costRate(fields, fieldOutputCost) == nil {
		return Entry{}, false
	}
	rates, ok := communityRates(provider, fields)
	if !ok {
		return Entry{}, false
	}
	return Entry{
		Provider: provider, BillingSurface: communityBillingSurface, Region: communityRegion,
		Tier: communityTier, CanonicalModel: model, Family: model,
		EffectiveFrom: time.Unix(0, 0).UTC(), Currency: communityCurrency, Unit: communityUnit,
		ToolUnit: communityToolUnit, Rates: rates, SourceURL: CommunityTableURL,
		LongContext: communityLongContext(provider, fields),
	}, true
}

// communityRates 按 spec §4.2 的映射表取值:Anthropic 的缓存写是 5m 档,OpenAI 是通用缓存写。
func communityRates(provider string, fields map[string]json.RawMessage) (Rates, bool) {
	values := perTokenRates{
		input: costRate(fields, fieldInputCost), output: costRate(fields, fieldOutputCost),
		cacheRead: costRate(fields, fieldCacheReadCost),
	}
	write := costRate(fields, fieldCacheWriteCost)
	if provider == providerAnthropic {
		values.cacheWrite5m = write
		values.cacheWrite1h = anthropicOneHourWrite(fields, values.input)
	} else {
		values.cacheWrite = write
	}
	return values.rates()
}

func (values perTokenRates) rates() (Rates, bool) {
	var rates Rates
	slots := []struct {
		value  *big.Rat
		target **string
	}{
		{values.input, &rates.Input}, {values.output, &rates.Output}, {values.cacheRead, &rates.CacheRead},
		{values.cacheWrite, &rates.CacheWrite}, {values.cacheWrite5m, &rates.CacheWrite5m},
		{values.cacheWrite1h, &rates.CacheWrite1h},
	}
	for _, slot := range slots {
		if slot.value == nil {
			continue
		}
		text, ok := mtokRate(slot.value)
		if !ok {
			return Rates{}, false
		}
		*slot.target = &text
	}
	return rates, true
}
