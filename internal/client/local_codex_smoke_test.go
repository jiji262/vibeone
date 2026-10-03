package client

import (
	"testing"

	"cursor/internal/codexauth"
	"cursor/internal/testhome"
)

// TestLocalCodexRealModelsSmoke 用真实本机凭据验证私有 models 端点契约
// (client_version 必需、{"models":[...]} 结构、条目字段名)。只读请求,
// 不消耗推理配额,但仍须用户知情:设置环境变量方可执行。
func TestLocalCodexRealModelsSmoke(t *testing.T) {
	testhome.RealHome(t, "VIBEONE_LOCAL_CODEX_SMOKE", "真实账号 smoke:须用户知情并设置 VIBEONE_LOCAL_CODEX_SMOKE=1")
	state := codexauth.Load()
	if state.Status != codexauth.StatusOK {
		t.Skipf("本机 Codex 登录态不可用: %s", state.Status)
	}
	result, err := discoverLocalCodexModels()
	if err != nil {
		t.Fatalf("真实模型发现失败: %v", err)
	}
	if len(result.Models) == 0 {
		t.Fatal("真实端点未返回模型")
	}
	for _, model := range result.Models {
		t.Logf("model: id=%s display=%s", model.ID, model.DisplayName)
	}
}
