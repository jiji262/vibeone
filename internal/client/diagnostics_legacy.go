package client

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"cursor/internal/appdata"
)

// 只在用户生成诊断预览时使用。旧版本可能已将这些值写入日志。
// 不初始化旧服务，不修改文件，无法安全读取时省略日志段。
const maxLegacyReportBytes = 64 << 10

type legacyReportToken struct {
	Payload   string
	Signature string
}

// 旧日志在写入时可能已截断，文件缺失时仍需按两种历史格式识别残余前缀。
var legacyKeyPattern = regexp.MustCompile(`(?i)VBON(?:(?:-?[A-Z0-9]{4}){4}|(?:-?[A-Z0-9]{4}){0,3}-?[A-Z0-9]{0,3}(…))`)

func maskLegacyKeys(s string) string {
	return legacyKeyPattern.ReplaceAllString(s, "[REDACTED]$1")
}

func legacyReportSecrets() ([]string, bool) {
	const name = "license.json"
	dir := appdata.DataRootPath()
	info, err := os.Lstat(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLegacyReportBytes {
		return nil, false
	}
	file, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxLegacyReportBytes+1))
	var previous struct {
		LicenseKey  string
		LongLicense legacyReportToken
		ShortToken  legacyReportToken
	}
	if err != nil || len(data) > maxLegacyReportBytes || json.Unmarshal(data, &previous) != nil {
		return nil, false
	}
	key := strings.ToUpper(strings.ReplaceAll(previous.LicenseKey, "-", ""))
	secrets := []string{
		previous.LicenseKey, key,
		previous.LongLicense.Payload, previous.LongLicense.Signature,
		previous.ShortToken.Payload, previous.ShortToken.Signature,
	}
	// 旧版会一并保存长短凭据。只有字段完整时才附加旧日志。
	for _, value := range secrets {
		if strings.TrimSpace(value) == "" {
			return nil, false
		}
	}
	return secrets, true
}
