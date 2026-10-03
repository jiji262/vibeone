package codexauth

import (
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/clients"
)

// TestSnapshotWrittenByClientsEngineIsFound 钉住两端路径一致:接管引擎写快照的位置
// 就是本包读快照的位置。曾经不一致——本包读 ~/.vibeone/clients/original,
// 而引擎写在 ~/.vibeone/data/usage/clients/original,快照回退因此从未生效。
func TestSnapshotWrittenByClientsEngineIsFound(t *testing.T) {
	home := setTempHome(t)
	token := fakeJWT(t, map[string]any{
		"exp":               time.Now().Add(time.Hour).Unix(),
		"chatgpt_plan_type": "pro",
	})
	live := testLivePath(home)
	writeAuthT(t, live, map[string]any{
		"OPENAI_API_KEY": "sk-real",
		"tokens":         map[string]any{"access_token": token, "account_id": "acct-1"},
	})

	// 走接管引擎的真实捕获路径落快照,而不是测试自己拼路径。
	if err := clients.CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	// 接管后 live 只剩占位 key,凭据只能来自快照。
	writeAuthT(t, live, map[string]any{"OPENAI_API_KEY": serverconfig.RelayPlaceholderKey})

	state := Load()
	if state.Source != "snapshot" {
		t.Fatalf("凭据来源为 %q,期望 snapshot(快照读写路径不一致)", state.Source)
	}
	if state.Status != StatusOK || state.AccountID != "acct-1" || state.PlanType != "pro" {
		t.Fatalf("快照凭据未被正确读出: %+v", state)
	}
}
