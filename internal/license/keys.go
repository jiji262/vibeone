package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"strings"
)

// 接入参数由 License Hub 控制台的「接入」页给出。
const (
	// defaultAPIBase 是激活服务的基础地址，客户端在其后拼接 /activate、/heartbeat 等路径。
	defaultAPIBase = "https://dy.navs.dpdns.org/api/v1/vibeone"
	// KeyPrefix 是本产品激活码的固定前缀，用于本地预校验。
	KeyPrefix = "VBON"
	// apiBaseEnv 允许自建 Hub 或测试环境覆盖服务地址。
	apiBaseEnv = "VIBEONE_LICENSE_API"
	// defaultRenewalURL 是授权到期后引导用户续期的产品页。
	// 该页面尚未上线，此处先预留地址，上线后无需改客户端代码。
	defaultRenewalURL = "https://dy.navs.dpdns.org/p/vibeone"
	// renewalURLEnv 允许覆盖续期页地址。
	renewalURLEnv = "VIBEONE_RENEWAL_URL"
)

// envOverride 读取覆盖变量，未设置返回空串。
func envOverride(name string) string {
	return strings.TrimSpace(os.Getenv(name))
}

// RenewalURL 返回续期引导页地址。
func RenewalURL() string {
	if custom := envOverride(renewalURLEnv); custom != "" {
		return custom
	}
	return defaultRenewalURL
}

// trustedPublicKeysB64 是签发方的 Ed25519 公钥（标准 base64、32 字节裸公钥）。
// 密钥轮转期必须同时内置 active 与 rotated 两把，等所有客户端升级后才能移除旧的；
// 只留新公钥会让存量用户的 token 全部验签失败。
var trustedPublicKeysB64 = []string{
	"TFdmr72OAX52I/UcxjBFZvrvytpt/TUJS2yBOXRqtzg=", // v1 · active
}

// APIBase 返回激活服务基础地址，末尾不带斜杠。
func APIBase() string {
	if custom := envOverride(apiBaseEnv); custom != "" {
		return strings.TrimRight(custom, "/")
	}
	return defaultAPIBase
}

// trustedKeys 解析内置公钥；格式非法的条目直接跳过，不影响其余公钥。
func trustedKeys() []ed25519.PublicKey {
	keys := make([]ed25519.PublicKey, 0, len(trustedPublicKeysB64))
	for _, encoded := range trustedPublicKeysB64 {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			continue
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys
}
