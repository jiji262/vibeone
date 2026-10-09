package pricing

// 规则名会原样落进 attempt 的 cost_formula / cost_unknown_reason,是用户排错的入口,
// 所以两处兜底都要有各自可检索的名字,不能混进笼统的 "base"。
const (
	ruleExtrapolatedEarliest   = "extrapolated_earliest"
	ruleLongContextAssumedBase = "long_context_dimension_assumed_base"
	ruleAssumptionSeparator    = "+"
)

// estimateAssumptions 记录本次定价里「目录没直说、由我们兜底」的让步。
type estimateAssumptions struct {
	extrapolatedPrice  bool // 调用早于目录最早条目,按最早已知价外推
	assumedBaseContext bool // 长上下文维度未知,按未超阈值处理
	communityPrice     bool // 精选表不认识该模型,按 LiteLLM 社区价估算
}

// apply 只在真的算出金额(或区间)时生效:给 Rule 加可检索前缀并降级置信度。
// 拒算路径保留原本的 rejection reason——加前缀只会干扰排错。
func (assumptions estimateAssumptions) apply(result Result) Result {
	if !assumptions.any() || result.CostNanoUSD == nil && result.CostRange == nil {
		return result
	}
	if assumptions.extrapolatedPrice {
		// assumedBaseContext 已经由 multipliers 写进 Rule 本体,这里只补前缀。
		result.Rule = ruleExtrapolatedEarliest + ruleAssumptionSeparator + result.Rule
	}
	if assumptions.communityPrice {
		result.Rule = CommunityRulePrefix + result.Rule
	}
	if result.Confidence == ConfidenceExact {
		// ConfidenceLower 之类更具体的档已说明了不确定性来源,不覆盖。
		result.Confidence = ConfidenceApproximate
	}
	return result
}

func (assumptions estimateAssumptions) any() bool {
	return assumptions.extrapolatedPrice || assumptions.assumedBaseContext || assumptions.communityPrice
}
