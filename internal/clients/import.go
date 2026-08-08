package clients

import (
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// ProviderDraft 是从客户端 live 配置读出的第三方渠道草稿,
// 供前端「收录现有配置」预填(spec §3.3 首次接管向导第 1 步)。全程只读。
type ProviderDraft struct {
	ClientID     string `json:"clientId"`
	Found        bool   `json:"found"`
	ProviderType string `json:"providerType"`
	BaseURL      string `json:"baseURL"`
	APIKey       string `json:"apiKey"`
}

// ImportExisting 读取 live 配置里的第三方 BaseURL/Key。
// 本应用自己的占位残留(localhost 地址/占位 key)不算第三方配置,返回 Found=false。
func ImportExisting(clientID string) (ProviderDraft, error) {
	providerType := serverconfig.ClientProviderType(clientID)
	if providerType == "" {
		return ProviderDraft{}, fmt.Errorf("未知客户端 %s", clientID)
	}
	draft := ProviderDraft{ClientID: clientID, ProviderType: providerType}
	baseURL, apiKey := liveThirdPartyTarget(clientID)
	if baseURL == "" || apiKey == "" || isLocalhost(baseURL) || apiKey == serverconfig.RelayPlaceholderKey {
		return draft, nil
	}
	draft.Found = true
	draft.BaseURL = baseURL
	draft.APIKey = apiKey
	return draft, nil
}

func liveThirdPartyTarget(clientID string) (string, string) {
	if clientID == serverconfig.ClientClaudeCode {
		env := claudeLiveEnvLoose()
		baseURL, _ := env["ANTHROPIC_BASE_URL"].(string)
		apiKey, _ := env["ANTHROPIC_AUTH_TOKEN"].(string)
		if strings.TrimSpace(apiKey) == "" {
			apiKey, _ = env["ANTHROPIC_API_KEY"].(string)
		}
		return strings.TrimSpace(baseURL), strings.TrimSpace(apiKey)
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return "", ""
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "", ""
	}
	baseURL := scanTOMLString(string(data), "base_url")
	apiKey, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string)
	return strings.TrimSpace(baseURL), strings.TrimSpace(apiKey)
}
