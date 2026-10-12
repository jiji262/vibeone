// provider_models_local_codex.go 实现本机 Codex 账号(ChatGPT 订阅)的模型发现。
// 私有端点响应结构是 {"models":[...]} 而非标准 {"data":[...]},且必须携带
// client_version 查询参数(缺失即 400),故独立于通用发现路径实现。
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"cursor/internal/codexauth"
	"cursor/internal/netproxy"
)

const (
	// localCodexCredentialSource 与 serverconfig.CredentialSourceLocalCodex 同值。
	localCodexCredentialSource = "local-codex"
	localCodexModelsURL        = "https://chatgpt.com/backend-api/codex/models"
	// localCodexClientVersion:端点要求该参数存在(缺失 → 400 Field required),
	// 取值采用实测通过的 Codex CLI 版本号(设计 spec §3.3 UA 实测),语义未见约束。
	localCodexClientVersion = "0.146.0"
)

// localCodexModelsURLOverride 仅供测试注入假上游;生产恒为空。
var localCodexModelsURLOverride = ""

// localCodexModelEntry 覆盖私有端点模型条目可能出现的字段名。该端点无公开
// 契约,字段按宽松兼容处理,真实响应以 Task 6 smoke 实测为准。
type localCodexModelEntry struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Model       string `json:"model"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Title       string `json:"title"`
}

func discoverLocalCodexModels() (ProviderModelDiscoveryResult, error) {
	// Explicit discovery must observe CLI re-login or credential removal, not cached tokens.
	codexauth.Load()
	token := codexauth.Token()
	if strings.TrimSpace(token) == "" {
		return ProviderModelDiscoveryResult{}, errors.New("未检测到本机 Codex 登录，请先运行 codex login")
	}
	endpoint := localCodexModelsURL
	if localCodexModelsURLOverride != "" {
		endpoint = localCodexModelsURLOverride
	}
	endpoint += "?client_version=" + localCodexClientVersion
	ctx, cancel := context.WithTimeout(context.Background(), providerModelDiscoveryTimeout)
	defer cancel()
	models, err := fetchLocalCodexModels(ctx, netproxy.NewHTTPClient(providerModelDiscoveryTimeout), endpoint, token)
	if err != nil {
		return ProviderModelDiscoveryResult{}, err
	}
	return ProviderModelDiscoveryResult{Endpoint: endpoint, Models: models}, nil
}

func fetchLocalCodexModels(ctx context.Context, client *http.Client, endpoint string, token string) ([]ProviderModelOption, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("创建模型列表请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("拉取模型列表超时")
		}
		return nil, fmt.Errorf("拉取模型列表失败: %w", err)
	}
	defer response.Body.Close()
	body, err := readLimitedProviderDiscoveryBody(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, buildLocalCodexModelsError(response.StatusCode, body, token)
	}
	return parseLocalCodexModelList(body)
}

// buildLocalCodexModelsError 处理非 2xx:401 标记失效并引导重新登录;
// 其余错误文案一律经 redactProviderDiscoverySecrets 打码(凭据铁律)。
func buildLocalCodexModelsError(statusCode int, body []byte, token string) error {
	if statusCode == http.StatusUnauthorized {
		if strings.Contains(strings.ToLower(string(body)), "token_invalidated") {
			codexauth.MarkInvalid()
		}
		return &providerModelDiscoveryHTTPError{
			statusCode: statusCode,
			message:    "本机 Codex 登录态已失效，请重新运行 codex login 后重试",
		}
	}
	message := providerDiscoveryErrorMessage(body)
	if message == "" {
		message = http.StatusText(statusCode)
	}
	message = redactProviderDiscoverySecrets(message, token, nil)
	return &providerModelDiscoveryHTTPError{statusCode: statusCode, message: message}
}

func parseLocalCodexModelList(body []byte) ([]ProviderModelOption, error) {
	var payload struct {
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("模型列表接口未返回兼容的 JSON 数据")
	}
	if payload.Models == nil {
		return nil, errors.New("模型列表响应缺少 models 数组")
	}
	models := make([]ProviderModelOption, 0, len(payload.Models))
	seen := make(map[string]struct{}, len(payload.Models))
	for _, raw := range payload.Models {
		option, ok := parseLocalCodexModelEntry(raw)
		if !ok {
			continue
		}
		if _, exists := seen[option.ID]; exists {
			continue
		}
		seen[option.ID] = struct{}{}
		models = append(models, option)
	}
	if len(models) == 0 {
		return nil, errors.New("模型列表响应未包含可识别的模型条目")
	}
	sort.SliceStable(models, func(left int, right int) bool {
		leftName := strings.ToLower(models[left].DisplayName)
		rightName := strings.ToLower(models[right].DisplayName)
		if leftName == rightName {
			return models[left].ID < models[right].ID
		}
		return leftName < rightName
	})
	return models, nil
}

func parseLocalCodexModelEntry(raw json.RawMessage) (ProviderModelOption, bool) {
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		id := strings.TrimSpace(asString)
		if id == "" {
			return ProviderModelOption{}, false
		}
		return ProviderModelOption{ID: id, DisplayName: id}, true
	}
	var entry localCodexModelEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return ProviderModelOption{}, false
	}
	id := firstNonEmptyString(entry.ID, entry.Slug, entry.Model, entry.Name)
	if id == "" {
		return ProviderModelOption{}, false
	}
	return ProviderModelOption{ID: id, DisplayName: firstNonEmptyString(entry.DisplayName, entry.Title, id)}, true
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
