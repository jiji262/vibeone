package store

import (
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// usedAttemptDims 是仍被调用行引用的 attempt 维度和各自的行数。按维度列汇总从这里取:只扫一遍
// 整数列,不为每一行去查维度文本。
const usedAttemptDims = `(SELECT c.attempt_dim AS dim,COUNT(*) AS calls FROM calls c
	WHERE c.attempt_dim IS NOT NULL GROUP BY c.attempt_dim) used JOIN attempt_dims a ON a.id=used.dim`

// approximateAttemptCondition 认的是冻结在库里的来源:按社区价定出的价记作近似。
const approximateAttemptCondition = `a.cost_covered=1 AND a.cost_source='` +
	string(pricing.CostSourceCommunity) + `'`

// attemptMetricsSQL 按 request 汇总 attempt 的费用、覆盖率与近似部分。整库重建与按桶增量
// 重建共用这一份,scope 只决定取哪些 attempt(JOIN/WHERE),两条路径写出的桶指标才一致。
func attemptMetricsSQL(scope string) string {
	return `SELECT a.request_id,
	SUM(CASE WHEN a.cost_covered=1 AND a.cost_micro_usd IS NOT NULL THEN a.cost_micro_usd ELSE 0 END) cost,
	SUM(CASE WHEN a.cost_covered=1 THEN 1 ELSE 0 END) priced_attempts,COUNT(*) total_attempts,
	SUM(CASE WHEN a.cost_covered=1 THEN ` + attemptTokenExpression("a") + ` ELSE 0 END) priced_tokens,
	SUM(` + attemptTokenExpression("a") + `) total_tokens,
	SUM(CASE WHEN ` + approximateAttemptCondition + ` THEN 1 ELSE 0 END) approximate_attempts,
	SUM(CASE WHEN ` + approximateAttemptCondition + ` AND a.cost_micro_usd IS NOT NULL
		THEN a.cost_micro_usd ELSE 0 END) approximate_cost,
	SUM(CASE WHEN a.error<>'' OR a.http_status>=400 OR a.status='error' THEN 1 ELSE 0 END) errors
	FROM network_attempts a ` + scope + ` GROUP BY a.request_id`
}

// requestMetricsColumns 是外层 SELECT 里接 attemptMetricsSQL 的列,顺序与
// scanRequestProjectMetrics 的扫描目标一一对应。
const requestMetricsColumns = `COALESCE(s.project,''),m.cost,
	COALESCE(m.total_attempts,0)>0 AND m.total_attempts=m.priced_attempts,
	COALESCE(m.priced_attempts,0),COALESCE(m.total_attempts,0),
	COALESCE(m.priced_tokens,0),COALESCE(m.total_tokens,0),
	COALESCE(m.approximate_attempts,0),COALESCE(m.approximate_cost,0),COALESCE(m.errors,0)`

// addApproximateCoverage 在快照价口径下把社区价定出的调用计入近似部分。
func addApproximateCoverage(coverage *usage.PriceCoverage, attempt usage.NetworkAttempt, cost int64) {
	if attempt.CostSource != string(pricing.CostSourceCommunity) {
		return
	}
	coverage.ApproximateAttempts++
	coverage.ApproximateCostMicroUSD = saturatingAdd(coverage.ApproximateCostMicroUSD, cost)
}
