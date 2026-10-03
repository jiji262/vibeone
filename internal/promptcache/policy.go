// Package promptcache 解析模型能力、endpoint 与用户覆盖，生成 provider 缓存策略。
package promptcache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"

	"cursor/internal/modelcaps"
	"cursor/internal/modelchannel"
)

type Mode string

const (
	ModeAuto     Mode = "auto"
	ModeOff      Mode = "off"
	ModeImplicit Mode = "implicit"
	ModeHybrid   Mode = "hybrid"
)

type ImagePlacement string

const (
	ImagePlacementAuto             ImagePlacement = "auto"
	ImagePlacementPreserve         ImagePlacement = "preserve"
	ImagePlacementRelocateLastUser ImagePlacement = "relocate-last-user"
)

type Policy struct {
	Mode              Mode
	Implicit          bool
	Explicit          bool
	TTL               string
	MinimumTokens     int
	MaxExplicitWrites int
	Reason            string
}

func NormalizeMode(value string) Mode {
	switch Mode(strings.ToLower(strings.TrimSpace(value))) {
	case ModeOff:
		return ModeOff
	case ModeImplicit:
		return ModeImplicit
	case ModeHybrid:
		return ModeHybrid
	default:
		return ModeAuto
	}
}

func NormalizeImagePlacement(value string) ImagePlacement {
	switch ImagePlacement(strings.ToLower(strings.TrimSpace(value))) {
	case ImagePlacementPreserve:
		return ImagePlacementPreserve
	case ImagePlacementRelocateLastUser:
		return ImagePlacementRelocateLastUser
	default:
		return ImagePlacementAuto
	}
}

// ResolveOpenAI 对 auto 采取保守策略：只有明确支持 explicit 的官方/已知端点启用 hybrid，
// 其他兼容端点保留 implicit；用户显式覆盖仍会经过模型与 endpoint 能力校验。
func ResolveOpenAI(modelID string, endpoint string, baseURL string, override string) Policy {
	capability := modelcaps.Lookup("openai", modelID).PromptCache
	shape := modelchannel.OpenAIEndpointShape(endpoint)
	mode := NormalizeMode(override)
	if mode == ModeOff || !capability.Implicit {
		return Policy{Mode: ModeOff, Reason: "disabled_or_unsupported"}
	}
	autoCompatibleFallback := false
	if mode == ModeAuto {
		if shape == "responses" && capability.Explicit && trustedExplicitOpenAIEndpoint(baseURL) {
			mode = ModeHybrid
		} else {
			mode = ModeImplicit
			autoCompatibleFallback = true
		}
	}
	if mode == ModeHybrid && (shape != "responses" || !capability.Explicit) {
		return Policy{
			Mode:          ModeImplicit,
			Implicit:      true,
			MinimumTokens: capability.MinimumTokens,
			Reason:        "explicit_unsupported_fallback",
		}
	}
	policy := Policy{
		Mode:              mode,
		Implicit:          true,
		Explicit:          mode == ModeHybrid,
		MinimumTokens:     capability.MinimumTokens,
		MaxExplicitWrites: capability.MaxExplicitWrites,
		Reason:            "resolved",
	}
	if autoCompatibleFallback {
		policy.Reason = "auto_compatible_implicit"
	}
	if capability.Explicit && !autoCompatibleFallback {
		policy.TTL = "30m"
	}
	return policy
}

func ResolveAnthropicImagePlacement(override string) ImagePlacement {
	placement := NormalizeImagePlacement(override)
	if placement == ImagePlacementAuto {
		return ImagePlacementPreserve
	}
	return placement
}

// DomainID 返回不含密钥明文的缓存域标识，用于诊断和分桶。
func DomainID(provider string, channelID string, baseURL string, endpoint string, modelID string) string {
	return shortHash(strings.Join([]string{
		strings.ToLower(strings.TrimSpace(provider)),
		strings.TrimSpace(channelID),
		normalizeURL(baseURL),
		normalizeEndpoint(endpoint),
		strings.ToLower(strings.TrimSpace(modelID)),
	}, "\n"))
}

// RouteID 仅描述 provider 路由，不包含账号或模型，用于区分 endpoint/region reset。
func RouteID(provider string, baseURL string, endpoint string) string {
	return shortHash(strings.Join([]string{
		strings.ToLower(strings.TrimSpace(provider)),
		normalizeURL(baseURL),
		normalizeEndpoint(endpoint),
	}, "\n"))
}

func shortHash(payload string) string {
	if strings.Trim(payload, "\n") == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])[:16]
}

func normalizeEndpoint(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if parsed, err := url.Parse(trimmed); err == nil && parsed.IsAbs() {
		return normalizeURL(trimmed)
	}
	return strings.ToLower(strings.TrimRight(trimmed, "/"))
}

func CanonicalHash(value any) string {
	payload, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])[:16]
}

func CanonicalEqual(left any, right any) bool {
	leftPayload, leftErr := json.Marshal(left)
	rightPayload, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && string(leftPayload) == string(rightPayload)
}

func trustedExplicitOpenAIEndpoint(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	return host == "api.openai.com" || strings.HasSuffix(host, ".openai.azure.com") || strings.HasSuffix(host, ".services.ai.azure.com")
}

func normalizeURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/")
}
