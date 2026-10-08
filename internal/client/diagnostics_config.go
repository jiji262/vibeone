package client

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

const (
	diagnosticInvalidHost     = "invalid"
	diagnosticUnresolvedTier  = "unresolved"
	diagnosticCredentialKey   = "apiKey"
	diagnosticCredentialEmpty = "none"
)

// writeConfig 只写配置的形态:渠道数量、类型、凭据来源、host、模型数、端点形态与客户端档位绑定。
// apiKey 与请求头取值一律不输出(不是输出后再靠脱敏遮住);地址只给 host,且默认隐藏。
func (b *diagnosticBuilder) writeConfig(cfg serverconfig.Config, cfgErr error) {
	b.section("config")
	if cfgErr != nil {
		b.line("unavailable: %s", b.quoted(cfgErr.Error()))
		return
	}
	b.line("providers: %d", len(cfg.Providers))
	for _, provider := range cfg.Providers {
		b.line("- %s", b.providerShape(provider))
	}
	b.line("routing: mode=%s cursorModels=%d", orNone(cfg.Routing.Mode), len(cfg.ModelAdapters))
	b.line("clients:")
	for _, clientID := range []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex} {
		b.line("- %s", clientBindingShape(cfg, clientID))
	}
}

func (b *diagnosticBuilder) providerShape(provider serverconfig.ProviderConfig) string {
	parts := []string{
		"id=" + orNone(provider.ID), "type=" + orNone(provider.Type), "credential=" + credentialShape(provider),
		"host=" + b.hostOf(provider.BaseURL),
		fmt.Sprintf("models=%d enabled=%d", len(provider.Models), enabledModelCount(provider.Models)),
	}
	if endpoints := endpointShapes(provider.Models); endpoints != "" {
		parts = append(parts, "endpoints="+endpoints)
	}
	if strings.TrimSpace(provider.ModelsURL) != "" {
		parts = append(parts, "modelsHost="+b.hostOf(provider.ModelsURL))
	}
	if provider.CustomHeadersEnabled {
		parts = append(parts, fmt.Sprintf("customHeaders=%d", customHeaderCount(provider.CustomHeadersJSON)))
	}
	return strings.Join(parts, " ")
}

// hostOf 只取 URL 的 host(含端口,不含账号密码、路径与 query);隐藏地址时整段换成 hidden。
func (b *diagnosticBuilder) hostOf(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return diagnosticNone
	}
	if !b.showHosts {
		return diagnosticHiddenHost
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return diagnosticInvalidHost
	}
	return parsed.Host
}

// hostValue 处理摘要里已经只有 host 的字段。
func (b *diagnosticBuilder) hostValue(host string) string {
	if !b.showHosts {
		return diagnosticHiddenHost
	}
	return b.quoted(host)
}

func credentialShape(provider serverconfig.ProviderConfig) string {
	switch {
	case provider.CredentialSource != "":
		return provider.CredentialSource
	case strings.TrimSpace(provider.APIKey) != "":
		return diagnosticCredentialKey
	default:
		return diagnosticCredentialEmpty
	}
}

func enabledModelCount(models []serverconfig.ProviderModelConfig) int {
	count := 0
	for _, model := range models {
		if model.Enabled {
			count++
		}
	}
	return count
}

// endpointShapes 列出模型用到的 OpenAI 端点形态(去重、排序);Anthropic 渠道没有这一项。
func endpointShapes(models []serverconfig.ProviderModelConfig) string {
	shapes := []string{}
	for _, model := range models {
		if endpoint := strings.TrimSpace(model.OpenAIEndpoint); endpoint != "" && !slices.Contains(shapes, endpoint) {
			shapes = append(shapes, endpoint)
		}
	}
	slices.Sort(shapes)
	return strings.Join(shapes, ",")
}

// customHeaderCount 只数请求头个数,名称与取值都不输出;解析不了时为 0。
func customHeaderCount(raw string) int {
	var headers map[string]string
	if json.Unmarshal([]byte(raw), &headers) != nil {
		return 0
	}
	return len(headers)
}

// clientBindingShape 写出客户端开关、主 Provider 与每个档位实际解析到的 Provider ID。
func clientBindingShape(cfg serverconfig.Config, clientID string) string {
	binding := cfg.Clients[clientID]
	parts := []string{clientID, fmt.Sprintf("enabled=%t", binding.Enabled), "primary=" + orNone(binding.PrimaryProviderID)}
	if !binding.Enabled {
		return strings.Join(parts, " ")
	}
	for _, tier := range serverconfig.ClientTiers(clientID) {
		target := diagnosticUnresolvedTier
		if provider, _, err := serverconfig.ResolveClientTierTarget(cfg, clientID, tier); err == nil {
			target = orNone(provider.ID)
		}
		parts = append(parts, tier+"="+target)
	}
	return strings.Join(parts, " ")
}
