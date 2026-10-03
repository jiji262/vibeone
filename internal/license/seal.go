package license

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
)

// sealSalt 参与本机封装密钥派生。它不是秘密（二进制里可见），
// 作用是让封装值与本机指纹绑定，而不是提供密码学保密性。
const sealSalt = "vibeone.license.seal.v1"

// sealKey 由本机指纹与封装盐派生封装密钥。
// 指纹变化（换机、拷贝凭据到别的机器）会导致封装校验失败。
func sealKey() []byte {
	sum := sha256.Sum256([]byte(sealSalt + "|" + Fingerprint()))
	return sum[:]
}

// sealPayload 是参与 MAC 计算的字段集合。
// 这些字段不在 Ed25519 签名覆盖范围内，但会影响授权判定
// （尤其是防回拨高水位），因此必须与本机绑定，否则手改文件即可延长授权。
type sealPayload struct {
	LicenseKey            string        `json:"licenseKey"`
	LongLicense           TokenEnvelope `json:"longLicense"`
	ShortToken            TokenEnvelope `json:"shortToken"`
	LastTrustedServerTime int64         `json:"lastTrustedServerTime"`
	MaxObservedTime       int64         `json:"maxObservedTime"`
}

// computeSeal 计算凭据的本机封装值。
func computeSeal(stored *storedLicense) string {
	if stored == nil {
		return ""
	}
	data, err := json.Marshal(sealPayload{
		LicenseKey:            stored.LicenseKey,
		LongLicense:           stored.LongLicense,
		ShortToken:            stored.ShortToken,
		LastTrustedServerTime: stored.LastTrustedServerTime,
		MaxObservedTime:       stored.MaxObservedTime,
	})
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, sealKey())
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifySeal 校验凭据是否属于本机且未被手工改写。
func verifySeal(stored *storedLicense) bool {
	if stored == nil || stored.Seal == "" {
		return false
	}
	expected := computeSeal(stored)
	if expected == "" {
		return false
	}
	return hmac.Equal([]byte(expected), []byte(stored.Seal))
}
