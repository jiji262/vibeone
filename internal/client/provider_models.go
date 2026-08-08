package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
	"cursor/internal/netproxy"
)

const (
	providerModelDiscoveryTimeout      = 15 * time.Second
	providerModelDiscoveryMaxBodyBytes = 2 * 1024 * 1024
	providerModelDiscoveryMaxPages     = 20
	providerModelDiscoveryMaxModels    = 5000
	anthropicAPIVersion                = "2023-06-01"
)

// ProviderModelDiscoveryRequest describes an unsaved provider draft used to
// query its model-list endpoint.
type ProviderModelDiscoveryRequest struct {
	Type                 string `json:"type"`
	BaseURL              string `json:"baseURL"`
	ModelsURL            string `json:"modelsURL"`
	APIKey               string `json:"apiKey"`
	CustomHeadersEnabled bool   `json:"customHeadersEnabled"`
	CustomHeadersJSON    string `json:"customHeadersJSON"`
	CredentialSource     string `json:"credentialSource"`
}

// ProviderModelOption is a provider model that can be selected in the UI.
type ProviderModelOption struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	OwnedBy     string `json:"ownedBy,omitempty"`
}

// ProviderModelDiscoveryResult returns the normalized endpoint and models.
type ProviderModelDiscoveryResult struct {
	Endpoint string                `json:"endpoint"`
	Models   []ProviderModelOption `json:"models"`
}

type providerModelListResponse struct {
	Data []struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		OwnedBy     string `json:"owned_by"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
}

type providerModelDiscoveryHTTPError struct {
	statusCode int
	message    string
}

func (err *providerModelDiscoveryHTTPError) Error() string {
	if err == nil {
		return "模型列表接口请求失败"
	}
	return fmt.Sprintf("模型列表接口返回 %d: %s", err.statusCode, err.message)
}

// DiscoverProviderModels queries OpenAI-compatible or Anthropic model-list
// endpoints without exposing provider credentials to browser networking.
func (s *ProxyService) DiscoverProviderModels(input ProviderModelDiscoveryRequest) (ProviderModelDiscoveryResult, error) {
	_ = s
	providerType := strings.ToLower(strings.TrimSpace(input.Type))
	if providerType != "openai" && providerType != "anthropic" {
		return ProviderModelDiscoveryResult{}, errors.New("Provider 类型仅支持 openai 或 anthropic")
	}
	if strings.TrimSpace(input.CredentialSource) == localCodexCredentialSource {
		// 本机账号渠道无静态密钥,绕开 apiKey 非空校验,走私有端点独立分支。
		if providerType != "openai" {
			return ProviderModelDiscoveryResult{}, errors.New("本机 Codex 账号渠道仅支持 openai 类型")
		}
		return discoverLocalCodexModels()
	}
	apiKey := strings.TrimSpace(input.APIKey)
	if apiKey == "" {
		return ProviderModelDiscoveryResult{}, errors.New("访问密钥不能为空")
	}
	endpoint, err := providerModelsEndpoint(providerType, input.BaseURL, input.ModelsURL)
	if err != nil {
		return ProviderModelDiscoveryResult{}, err
	}
	customHeaders, err := providerDiscoveryHeaders(input.CustomHeadersEnabled, input.CustomHeadersJSON)
	if err != nil {
		return ProviderModelDiscoveryResult{}, err
	}

	endpoints := []string{endpoint}
	if strings.TrimSpace(input.ModelsURL) == "" {
		endpoints = append(endpoints, providerModelDiscoveryFallbackEndpoints(providerType, input.BaseURL, endpoint)...)
	}

	ctx, cancel := context.WithTimeout(context.Background(), providerModelDiscoveryTimeout)
	defer cancel()
	client := netproxy.NewHTTPClient(providerModelDiscoveryTimeout)
	var discoveryErr error
	for index, candidate := range endpoints {
		models, fetchErr := fetchProviderModelPages(ctx, client, providerType, candidate, apiKey, customHeaders)
		if fetchErr == nil {
			return ProviderModelDiscoveryResult{
				Endpoint: candidate,
				Models:   models,
			}, nil
		}
		discoveryErr = fetchErr
		if index == 0 && !shouldTryProviderModelDiscoveryFallback(fetchErr) {
			break
		}
	}
	return ProviderModelDiscoveryResult{}, discoveryErr
}

func fetchProviderModelPages(ctx context.Context, client *http.Client, providerType string, endpoint string, apiKey string, customHeaders map[string]string) ([]ProviderModelOption, error) {
	models := make([]ProviderModelOption, 0)
	seen := make(map[string]struct{})
	nextURL := endpoint
	previousLastID := ""
	for page := 0; page < providerModelDiscoveryMaxPages; page++ {
		payload, err := fetchProviderModelPage(ctx, client, providerType, nextURL, apiKey, customHeaders)
		if err != nil {
			return nil, err
		}
		for _, item := range payload.Data {
			id := strings.TrimSpace(item.ID)
			if id == "" {
				continue
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			displayName := strings.TrimSpace(item.DisplayName)
			if displayName == "" {
				displayName = id
			}
			models = append(models, ProviderModelOption{
				ID:          id,
				DisplayName: displayName,
				OwnedBy:     strings.TrimSpace(item.OwnedBy),
			})
			if len(models) > providerModelDiscoveryMaxModels {
				return nil, fmt.Errorf("模型列表超过 %d 条，请使用自定义模型或更精确的列表接口", providerModelDiscoveryMaxModels)
			}
		}
		lastID := strings.TrimSpace(payload.LastID)
		if providerType != "anthropic" || !payload.HasMore {
			break
		}
		if page+1 >= providerModelDiscoveryMaxPages {
			return nil, fmt.Errorf("Anthropic 模型列表分页超过 %d 页", providerModelDiscoveryMaxPages)
		}
		if lastID == "" || lastID == previousLastID {
			return nil, errors.New("Anthropic 模型列表分页响应无效")
		}
		previousLastID = lastID
		nextURL, err = appendQueryParameter(endpoint, "after_id", lastID)
		if err != nil {
			return nil, err
		}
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

func fetchProviderModelPage(ctx context.Context, client *http.Client, providerType string, endpoint string, apiKey string, customHeaders map[string]string) (providerModelListResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return providerModelListResponse{}, fmt.Errorf("创建模型列表请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if providerType == "anthropic" {
		modeladapter.ApplyAnthropicCompatibleAuthHeaders(req, apiKey)
		req.Header.Set("anthropic-version", anthropicAPIVersion)
	} else {
		req.Header.Set("Authorization", "Bearer "+providerDiscoveryToken(apiKey))
	}
	for key, value := range customHeaders {
		req.Header.Set(key, value)
	}

	response, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return providerModelListResponse{}, errors.New("拉取模型列表超时")
		}
		return providerModelListResponse{}, fmt.Errorf("拉取模型列表失败: %w", err)
	}
	defer response.Body.Close()
	body, err := readLimitedProviderDiscoveryBody(response.Body)
	if err != nil {
		return providerModelListResponse{}, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message := providerDiscoveryErrorMessage(body)
		if message == "" {
			message = http.StatusText(response.StatusCode)
		}
		message = redactProviderDiscoverySecrets(message, apiKey, customHeaders)
		return providerModelListResponse{}, &providerModelDiscoveryHTTPError{
			statusCode: response.StatusCode,
			message:    message,
		}
	}
	var payload providerModelListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return providerModelListResponse{}, errors.New("模型列表接口未返回兼容的 JSON 数据")
	}
	if payload.Data == nil {
		return providerModelListResponse{}, errors.New("模型列表响应缺少 data 数组")
	}
	return payload, nil
}

func shouldTryProviderModelDiscoveryFallback(err error) bool {
	var statusErr *providerModelDiscoveryHTTPError
	if !errors.As(err, &statusErr) {
		return false
	}
	return statusErr.statusCode == http.StatusNotFound || statusErr.statusCode == http.StatusMethodNotAllowed
}

func providerModelDiscoveryFallbackEndpoints(providerType string, baseURL string, primary string) []string {
	if strings.ToLower(strings.TrimSpace(providerType)) != "openai" {
		return nil
	}
	normalizedBase, err := normalizeProviderDiscoveryURL(baseURL)
	if err != nil {
		return nil
	}
	parsed, err := url.Parse(normalizedBase)
	if err != nil {
		return nil
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) == 0 || !strings.EqualFold(segments[0], "openai") {
		return nil
	}
	parsed.Path = "/api/v1/models"
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	fallback := parsed.String()
	if fallback == primary {
		return nil
	}
	return []string{fallback}
}

func providerModelsEndpoint(providerType string, baseURL string, modelsURL string) (string, error) {
	if override := strings.TrimSpace(modelsURL); override != "" {
		return normalizeProviderDiscoveryURL(override)
	}
	normalizedBase, err := normalizeProviderDiscoveryURL(baseURL)
	if err != nil {
		return "", errors.New("接口地址不是合法的 http/https URL")
	}
	parsed, err := url.Parse(normalizedBase)
	if err != nil {
		return "", errors.New("接口地址不是合法 URL")
	}
	pathValue := strings.TrimRight(parsed.Path, "/")
	if hasTrailingVersionedResource(pathValue, "models") {
		parsed.Path = pathValue
		parsed.RawPath = ""
		parsed.Fragment = ""
		return parsed.String(), nil
	}
	for _, suffix := range []string{"/chat/completions", "/responses", "/messages"} {
		if strings.HasSuffix(strings.ToLower(pathValue), suffix) {
			pathValue = strings.TrimRight(pathValue[:len(pathValue)-len(suffix)], "/")
			break
		}
	}
	if !hasTrailingVersionSegment(pathValue) {
		pathValue += "/v1"
	}
	parsed.Path = strings.TrimRight(pathValue, "/") + "/models"
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func normalizeProviderDiscoveryURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", errors.New("仅支持 http/https URL")
	}
	return parsed.String(), nil
}

func hasTrailingVersionSegment(pathValue string) bool {
	segment := pathValue
	if index := strings.LastIndex(segment, "/"); index >= 0 {
		segment = segment[index+1:]
	}
	if len(segment) < 2 || strings.ToLower(segment[:1]) != "v" {
		return false
	}
	for index := 1; index < len(segment); index++ {
		if segment[index] < '0' || segment[index] > '9' {
			return false
		}
	}
	return true
}

func hasTrailingVersionedResource(pathValue string, resource string) bool {
	trimmed := strings.Trim(strings.TrimSpace(pathValue), "/")
	segments := strings.Split(trimmed, "/")
	if len(segments) < 2 || !strings.EqualFold(segments[len(segments)-1], strings.TrimSpace(resource)) {
		return false
	}
	return hasTrailingVersionSegment("/" + segments[len(segments)-2])
}

func appendQueryParameter(rawURL string, key string, value string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func providerDiscoveryHeaders(enabled bool, raw string) (map[string]string, error) {
	if !enabled {
		return map[string]string{}, nil
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &headers); err != nil || headers == nil {
		return nil, errors.New("自定义请求头必须是值为字符串的 JSON 对象")
	}
	for key := range headers {
		if strings.TrimSpace(key) == "" {
			return nil, errors.New("自定义请求头名称不能为空")
		}
	}
	return headers, nil
}

func providerDiscoveryToken(apiKey string) string {
	token := strings.TrimSpace(apiKey)
	if len(token) >= len("Bearer ") && strings.EqualFold(token[:len("Bearer ")], "Bearer ") {
		return strings.TrimSpace(token[len("Bearer "):])
	}
	return token
}

func redactProviderDiscoverySecrets(message string, apiKey string, customHeaders map[string]string) string {
	redacted := message
	secrets := []string{strings.TrimSpace(apiKey), providerDiscoveryToken(apiKey)}
	for _, value := range customHeaders {
		secrets = append(secrets, strings.TrimSpace(value))
	}
	for _, secret := range secrets {
		if secret != "" {
			redacted = strings.ReplaceAll(redacted, secret, "[REDACTED]")
		}
	}
	return redacted
}

func readLimitedProviderDiscoveryBody(reader io.Reader) ([]byte, error) {
	limited := io.LimitReader(reader, providerModelDiscoveryMaxBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("读取模型列表响应失败: %w", err)
	}
	if len(body) > providerModelDiscoveryMaxBodyBytes {
		return nil, errors.New("模型列表响应过大")
	}
	return body, nil
}

func providerDiscoveryErrorMessage(body []byte) string {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err == nil {
		if value, ok := payload["error"].(map[string]any); ok {
			if message, ok := value["message"].(string); ok {
				return strings.TrimSpace(message)
			}
		}
		if message, ok := payload["message"].(string); ok {
			return strings.TrimSpace(message)
		}
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 500 {
		text = text[:500]
	}
	return text
}
