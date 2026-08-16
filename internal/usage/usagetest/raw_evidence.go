// Package usagetest 提供测试专用开关。
package usagetest

import (
	"testing"

	"cursor/internal/usage"
)

// WithRawEvidence 在单个测试内临时打开原文证据保留。
// 生产默认 facts-only(RetainRawEvidence=false);历史上覆盖 raw
// 段/manifest/证据链的测试靠它维持对保留路径的回归覆盖。
func WithRawEvidence(t testing.TB) {
	t.Helper()
	previous := usage.RetainRawEvidence
	usage.RetainRawEvidence = true
	t.Cleanup(func() { usage.RetainRawEvidence = previous })
}
