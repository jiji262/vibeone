package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"cursor/internal/modelchannel"
)

const (
	DefaultBackendListenAddr                = "127.0.0.1:18090"
	DefaultProxyListenAddr                  = "127.0.0.1:18080"
	DefaultFrontendBaseURL                  = "http://127.0.0.1"
	DefaultRoutingMode                      = "local"
	DefaultProviderStreamIdleTimeoutSeconds = 240
	MinProviderStreamIdleTimeoutSeconds     = 30
	DefaultRelayListenAddr                  = "127.0.0.1:18081"
	// ClientClaudeCode / ClientCodex 是客户端绑定的固定 key。
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	// RelayPlaceholderKey 写进被接管客户端配置的占位密钥,兼作「检测并修复」的识别标记。
	RelayPlaceholderKey = "cursorhub-relay"
	// CredentialSourceLocalCodex 标记本机 Codex 账号渠道:凭据由 internal/codexauth
	// 运行时注入,配置里 apiKey 恒空。空串 = 普通 Provider(静态 apiKey)。
	CredentialSourceLocalCodex = "local-codex"
)

type RoutingConfig struct {
	Mode string `json:"mode" yaml:"mode"`
}

type HomeMetricsConfig struct {
	IncludeCacheWriteInHitRate bool `json:"includeCacheWriteInHitRate" yaml:"includeCacheWriteInHitRate"`
}

type Config struct {
	Log                       bool                           `json:"log" yaml:"log"`
	ProviderStreamIdleTimeout int                            `json:"providerStreamIdleTimeout" yaml:"providerStreamIdleTimeout"`
	BackendListenAddr         string                         `json:"backendListenAddr" yaml:"backendListenAddr"`
	ProxyListenAddr           string                         `json:"proxyListenAddr" yaml:"proxyListenAddr"`
	RelayListenAddr           string                         `json:"relayListenAddr" yaml:"relayListenAddr"`
	Clients                   map[string]ClientBindingConfig `json:"clients" yaml:"clients"`
	Providers                 []ProviderConfig               `json:"providers" yaml:"providers"`
	ModelAdapters             []ModelAdapterConfig           `json:"modelAdapters" yaml:"modelAdapters"`
	Routing                   RoutingConfig                  `json:"routing" yaml:"routing"`
	HomeMetrics               HomeMetricsConfig              `json:"homeMetrics" yaml:"homeMetrics"`
	LastAgentModelHash        string                         `json:"lastAgentModelHash" yaml:"lastAgentModelHash"`
}

func DefaultConfig() Config {
	return Config{
		Log:                       false,
		ProviderStreamIdleTimeout: DefaultProviderStreamIdleTimeoutSeconds,
		BackendListenAddr:         DefaultBackendListenAddr,
		ProxyListenAddr:           DefaultProxyListenAddr,
		RelayListenAddr:           DefaultRelayListenAddr,
		Clients:                   map[string]ClientBindingConfig{},
		Providers:                 []ProviderConfig{},
		ModelAdapters:             []ModelAdapterConfig{},
		Routing: RoutingConfig{
			Mode: DefaultRoutingMode,
		},
	}
}

func NormalizeConfig(input Config) (Config, error) {
	output := DefaultConfig()
	output.Log = input.Log
	output.ProviderStreamIdleTimeout = normalizeProviderStreamIdleTimeout(input.ProviderStreamIdleTimeout)
	backendListenAddr, err := normalizeListenAddr(input.BackendListenAddr, DefaultBackendListenAddr, "backendListenAddr")
	if err != nil {
		return Config{}, err
	}
	proxyListenAddr, err := normalizeListenAddr(input.ProxyListenAddr, DefaultProxyListenAddr, "proxyListenAddr")
	if err != nil {
		return Config{}, err
	}
	output.BackendListenAddr = backendListenAddr
	output.ProxyListenAddr = proxyListenAddr
	output.HomeMetrics.IncludeCacheWriteInHitRate = input.HomeMetrics.IncludeCacheWriteInHitRate
	output.LastAgentModelHash = strings.TrimSpace(input.LastAgentModelHash)
	output.Routing.Mode = normalizeRoutingMode(input.Routing.Mode)
	if output.Routing.Mode == "" {
		output.Routing.Mode = DefaultRoutingMode
	}
	if len(input.Providers) > 0 {
		providers, err := NormalizeProviderConfigs(input.Providers)
		if err != nil {
			return Config{}, err
		}
		output.Providers = providers
	} else {
		adapters, err := NormalizeModelAdapterConfigs(input.ModelAdapters)
		if err != nil {
			return Config{}, err
		}
		output.Providers = ProvidersFromModelAdapters(adapters)
	}
	adapters, err := EffectiveModelAdapters(output.Providers)
	if err != nil {
		return Config{}, err
	}
	output.ModelAdapters = adapters
	relayListenAddr, err := normalizeListenAddr(input.RelayListenAddr, DefaultRelayListenAddr, "relayListenAddr")
	if err != nil {
		return Config{}, err
	}
	output.RelayListenAddr = relayListenAddr
	clients, err := normalizeClients(input.Clients, output.Providers)
	if err != nil {
		return Config{}, err
	}
	output.Clients = clients
	return output, nil
}

func normalizeOptionalHTTPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", errors.New("invalid http url")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	return strings.TrimRight(parsed.String(), "/"), nil
}

func buildProviderConfigID(providerType string, baseURL string, displayName string, identityParts ...string) string {
	parts := []string{"provider", providerType, baseURL, displayName}
	parts = append(parts, identityParts...)
	return buildConfigID(parts...)
}

func buildProviderModelConfigID(providerID string, modelID string) string {
	return buildConfigID("model", providerID, modelID)
}

func buildConfigID(parts ...string) string {
	payload := strings.Join(parts, "\n")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])[:modelchannel.ChannelIDHexLength]
}

// normalizeCredentialSource 归一化凭据来源。未知取值显式报错而非静默抹除:
// 静默抹除会让渠道悄悄退化成「apiKey 为空的普通 Provider」,报错信息与真实
// 原因不符,极难排查(设计 spec §4.1 的教训)。
func normalizeCredentialSource(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "", CredentialSourceLocalCodex:
		return normalized, nil
	default:
		return "", fmt.Errorf("credentialSource 仅支持留空或 %s", CredentialSourceLocalCodex)
	}
}

func validateJSONMap(value string, fieldName string) error {
	text := strings.TrimSpace(value)
	if text == "" {
		return fmt.Errorf("模型适配器 %s 不能为空", fieldName)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return fmt.Errorf("模型适配器 %s 必须是合法 JSON 对象", fieldName)
	}
	if parsed == nil {
		return fmt.Errorf("模型适配器 %s 必须是 JSON 对象", fieldName)
	}
	return nil
}

func validateHeadersJSON(value string) error {
	text := strings.TrimSpace(value)
	if err := validateJSONMap(text, "customHeadersJSON"); err != nil {
		return err
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return errors.New("模型适配器 customHeadersJSON 的值必须是字符串")
	}
	for key := range parsed {
		if strings.TrimSpace(key) == "" {
			return errors.New("模型适配器 customHeadersJSON 的请求头名称不能为空")
		}
	}
	return nil
}

func normalizeReasoningEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "medium":
		return "medium"
	case "low", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeAnthropicThinkingEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "xhigh":
		return "xhigh"
	case "low", "medium", "high", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeListenAddr(value string, defaultValue string, fieldName string) (string, error) {
	addr := strings.TrimSpace(value)
	if addr == "" {
		addr = defaultValue
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%s 必须是 host:port 格式", fieldName)
	}
	if strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("%s host 不能为空", fieldName)
	}
	parsedPort, err := strconv.Atoi(port)
	if err != nil || parsedPort < 1 || parsedPort > 65535 {
		return "", fmt.Errorf("%s port 必须在 1-65535 之间", fieldName)
	}
	return net.JoinHostPort(host, strconv.Itoa(parsedPort)), nil
}

func normalizeProviderStreamIdleTimeout(value int) int {
	if value <= 0 {
		return DefaultProviderStreamIdleTimeoutSeconds
	}
	if value < MinProviderStreamIdleTimeoutSeconds {
		return MinProviderStreamIdleTimeoutSeconds
	}
	return value
}

func normalizeMaxCompletionTokens(value int) int {
	if value <= 0 {
		return 0
	}
	return value
}

func normalizeModelAdapterType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "openai":
		return "openai"
	case "anthropic":
		return "anthropic"
	default:
		return ""
	}
}

func normalizeRoutingMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "local":
		return "local"
	case "upstream":
		return "upstream"
	default:
		return ""
	}
}
