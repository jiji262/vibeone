package client

import (
	"errors"
	"io"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
	"cursor/internal/reqdiag"
	"cursor/internal/usage/otel"
)

const (
	// diagnosticAppLogName 是 logger 写在日志目录下的主日志文件名。
	diagnosticAppLogName = "app.log"
	// diagnosticLogTailLines 是诊断信息附带的 app.log 末尾行数。
	diagnosticLogTailLines = 300
	// diagnosticLogTailMaxBytes 是读 app.log 末尾的字节上限:超长行再多也不会把整份日志读进内存。
	diagnosticLogTailMaxBytes = 1 << 20
	// diagnosticLineMaxRunes 是诊断信息每一行的字数上限,先脱敏后截断(同 reqdiag 的规则)。
	diagnosticLineMaxRunes = 2000
)

// diagnosticRedactor 收齐本机全部凭据来源:配置里的 apiKey 与自定义头取值、本机 Codex 令牌、
// recorder 记住的已轮换旧秘密、OTel usage 令牌、旧版日志凭据与 Cursor 账号令牌;形态规则(Bearer、Basic、sk-、JWT、
// api-key 类名字、URL userinfo 与 query)和截断处残留前缀的遮蔽由 reqdiag 统一提供。空串与过短值由
// reqdiag.NewRedactor 跳过,不会把正文打碎。
func (s *ProxyService) diagnosticRedactor(cfg serverconfig.Config, recorder *reqdiag.Recorder, legacy []string) *reqdiag.Redactor {
	secrets := requestDiagnosticSecrets(cfg, codexauth.Token())
	secrets = append(secrets, recorder.RememberedSecrets()...)
	secrets = append(secrets, usageTokenSecrets()...)
	secrets = append(secrets, legacy...)
	secrets = append(secrets, s.cursorAccount.Secrets()...)
	return reqdiag.NewRedactor(secrets...)
}

// usageTokenSecrets 只读已有的 OTel 主令牌,并派生出写进 Claude/Codex 配置的两份来源令牌;
// 没有令牌或读不出时返回空,诊断信息照常生成(此时本机也不存在需要遮住的 usage 令牌)。
func usageTokenSecrets() []string {
	master, err := otel.ReadLocalToken()
	if err != nil {
		return nil
	}
	secrets := []string{master}
	derived, err := otel.DeriveSourceTokens(master)
	if err != nil {
		return secrets
	}
	for _, token := range derived {
		secrets = append(secrets, token)
	}
	return secrets
}

// tailLogLines 读文件末尾最多 maxBytes 字节,返回其中最后 maxLines 行;起点落在行中间时丢掉那半行。
// 只读:日志被并发截断时按实际读到的字节处理。
func tailLogLines(path string, maxLines int, maxBytes int64) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	start := max(info.Size()-maxBytes, 0)
	data := make([]byte, info.Size()-start)
	read, err := file.ReadAt(data, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	text := string(data[:read])
	if start > 0 {
		_, text, _ = strings.Cut(text, "\n")
	}
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return nil, nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}
