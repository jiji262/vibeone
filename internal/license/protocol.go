package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// crockfordAlphabet 是 Crockford Base32 字符集，不含 I L O U，避免人眼与手输歧义。
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// bodyLen 是激活码主体长度：15 位随机 + 1 位校验位。
const bodyLen = 16

var errInvalidKeyFormat = errors.New("激活码格式不正确")

// alphabetIndex 提供字符 → 索引的反查表。
var alphabetIndex = func() map[byte]int {
	table := make(map[byte]int, len(crockfordAlphabet))
	for i := 0; i < len(crockfordAlphabet); i++ {
		table[crockfordAlphabet[i]] = i
	}
	return table
}()

// TokenEnvelope 是服务端签发的 token 信封：payload 与 signature 均为 base64url（无 padding）。
type TokenEnvelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

// Policy 是服务端下发的校验策略。
type Policy struct {
	// HeartbeatDays 是建议的联网校验周期（天），只影响调度频率。
	HeartbeatDays int `json:"heartbeatDays"`
	// VerificationValidDays 是每张短 token 的有效期（天），决定最长离线时长。
	VerificationValidDays int `json:"verificationValidDays"`
}

// LongPayload 是长期凭据的载荷，激活时一次性签发并长期保存。
type LongPayload struct {
	Version              int    `json:"v"`
	Type                 string `json:"type"`
	KeyID                string `json:"keyId"`
	DeviceID             string `json:"deviceId"`
	ProductSKU           string `json:"productSku"`
	IssuedAt             int64  `json:"issuedAt"`
	EntitlementExpiresAt *int64 `json:"entitlementExpiresAt"`
}

// ShortPayload 是短期校验 token 的载荷，每次心跳换新。
type ShortPayload struct {
	Version              int    `json:"v"`
	Type                 string `json:"type"`
	KeyID                string `json:"keyId"`
	DeviceID             string `json:"deviceId"`
	IssuedAt             int64  `json:"issuedAt"`
	ExpiresAt            int64  `json:"expiresAt"`
	EntitlementExpiresAt *int64 `json:"entitlementExpiresAt"`
	Nonce                string `json:"nonce"`
}

// NormalizeKey 归一化用户输入的激活码：大写、去连字符、按 Crockford 规则修正易混字符。
// 前缀部分不做字符修正（前缀本身可能含 I/L/O）。
func NormalizeKey(input string) string {
	upper := strings.TrimSpace(strings.ReplaceAll(strings.ToUpper(input), "-", ""))
	if !strings.HasPrefix(upper, KeyPrefix) {
		return upper
	}
	body := strings.NewReplacer("I", "1", "L", "1", "O", "0").Replace(upper[len(KeyPrefix):])
	return KeyPrefix + body
}

// checksumChar 计算校验位：前 15 位在字符集中的索引求和后 mod 32。
func checksumChar(body15 string) byte {
	sum := 0
	for i := 0; i < len(body15); i++ {
		sum = (sum + alphabetIndex[body15[i]]) % len(crockfordAlphabet)
	}
	return crockfordAlphabet[sum]
}

// ParseKey 本地预校验激活码并返回归一化结果。
// 本地先挡一道能避免把服务端每 IP 每分钟 5 次的激活配额浪费在手滑输入上。
func ParseKey(input string) (string, error) {
	normalized := NormalizeKey(input)
	if !strings.HasPrefix(normalized, KeyPrefix) {
		return "", errInvalidKeyFormat
	}
	if len(normalized) != len(KeyPrefix)+bodyLen {
		return "", errInvalidKeyFormat
	}
	body := normalized[len(KeyPrefix):]
	for i := 0; i < bodyLen; i++ {
		if _, ok := alphabetIndex[body[i]]; !ok {
			return "", errInvalidKeyFormat
		}
	}
	if body[bodyLen-1] != checksumChar(body[:bodyLen-1]) {
		return "", errInvalidKeyFormat
	}
	return normalized, nil
}

// FormatKey 把归一化激活码还原成带连字符的展示形式。
func FormatKey(normalized string) string {
	if len(normalized) != len(KeyPrefix)+bodyLen {
		return normalized
	}
	body := normalized[len(KeyPrefix):]
	groups := make([]string, 0, 5)
	groups = append(groups, KeyPrefix)
	for i := 0; i < bodyLen; i += 4 {
		groups = append(groups, body[i:i+4])
	}
	return strings.Join(groups, "-")
}

// verifyEnvelope 校验 token 签名并把载荷解析进 out。
// 签名对象是 payload base64url 解码后的原始 JSON 字节，而不是 base64url 字符串本身。
func verifyEnvelope(env TokenEnvelope, out any) error {
	payloadBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(env.Payload, "="))
	if err != nil {
		return errors.New("凭据载荷无法解码")
	}
	signature, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(env.Signature, "="))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return errors.New("凭据签名无法解码")
	}
	verified := false
	for _, key := range trustedKeys() {
		if ed25519.Verify(key, payloadBytes, signature) {
			verified = true
			break
		}
	}
	if !verified {
		return errors.New("凭据签名校验失败")
	}
	if err := json.Unmarshal(payloadBytes, out); err != nil {
		return errors.New("凭据载荷格式异常")
	}
	return nil
}

// VerifyLong 校验并解析长期凭据。
func VerifyLong(env TokenEnvelope) (LongPayload, error) {
	var payload LongPayload
	if err := verifyEnvelope(env, &payload); err != nil {
		return LongPayload{}, err
	}
	if payload.Version != 1 || payload.Type != "long" {
		return LongPayload{}, errors.New("长期凭据类型不匹配")
	}
	if strings.TrimSpace(payload.KeyID) == "" || strings.TrimSpace(payload.DeviceID) == "" {
		return LongPayload{}, errors.New("长期凭据缺少必要字段")
	}
	return payload, nil
}

// VerifyShort 校验并解析短期凭据。
func VerifyShort(env TokenEnvelope) (ShortPayload, error) {
	var payload ShortPayload
	if err := verifyEnvelope(env, &payload); err != nil {
		return ShortPayload{}, err
	}
	if payload.Version != 1 || payload.Type != "short" {
		return ShortPayload{}, errors.New("短期凭据类型不匹配")
	}
	if payload.ExpiresAt <= 0 || payload.IssuedAt <= 0 {
		return ShortPayload{}, errors.New("短期凭据缺少有效期")
	}
	return payload, nil
}
