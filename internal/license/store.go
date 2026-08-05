package license

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// storedLicense 是落盘的激活凭据。token 原样保存字符串，不保存解析后的结构再重建，
// 避免任何序列化差异导致签名对不上。
type storedLicense struct {
	// LicenseKey 是归一化后的激活码，解绑设备时需要它作为鉴权。
	LicenseKey string `json:"licenseKey"`
	// LongLicense 是激活时签发的长期凭据，用于换取新的短 token。
	LongLicense TokenEnvelope `json:"longLicense"`
	// ShortToken 是当前的短期校验凭据，决定离线可用期限。
	ShortToken TokenEnvelope `json:"shortToken"`
	// Policy 是服务端下发的心跳与有效期策略。
	Policy Policy `json:"policy"`
	// LastTrustedServerTime 是最近一次服务端响应携带的时间戳。
	LastTrustedServerTime int64 `json:"lastTrustedServerTime"`
	// LastHeartbeatAt 是最近一次成功心跳的本地时间，仅用于展示。
	LastHeartbeatAt int64 `json:"lastHeartbeatAt"`
	// MaxObservedTime 是防时钟回拨的高水位。
	MaxObservedTime int64 `json:"maxObservedTime"`
	// LastAnnouncementID 用于让同一条公告只提示一次。
	LastAnnouncementID string `json:"lastAnnouncementId,omitempty"`
	// Seal 是与本机指纹绑定的 HMAC，覆盖那些不在 Ed25519 签名范围内、
	// 却会影响授权判定的字段（尤其是防回拨高水位）。
	// 把凭据文件拷到别的机器、或手工改写这些字段，都会导致校验失败。
	Seal string `json:"seal"`
}

// loadStored 读取凭据文件；文件不存在时返回 nil 而非错误。
func loadStored(path string) (*storedLicense, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var stored storedLicense
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}
	return &stored, nil
}

// saveStored 以 0600 权限原子写入凭据文件。
func saveStored(path string, stored *storedLicense) error {
	stored.Seal = computeSeal(stored)
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tempPath := path + ".tmp"
	if err := os.WriteFile(tempPath, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return err
	}
	return nil
}

// clearStored 删除凭据文件，文件不存在视为成功。
func clearStored(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
