package store

// cachedBucketMetricsVersion 4:PriceCoverage 带出近似(社区价)调用数与金额。
// v3 行没有这两项,读出来是 0——v3 写入时还不存在社区价,0 就是事实,不必重建。
const cachedBucketMetricsVersion = 4

// knownCostFieldMetricsVersion 是起用 cachedBucketMetrics.KnownCostMicroUSD 的版本;
// 更早的行把小计存在 aggregate.Bucket 上。升主版本号时这条分界不能跟着动。
const knownCostFieldMetricsVersion = 3
