package client

import (
	"encoding/json"
	"path/filepath"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
	"cursor/internal/logger"
	"cursor/internal/reqdiag"
)

// requestsLogFileName 是每请求摘要日志,与 app.log 同目录、各自独立的行数窗口。
const requestsLogFileName = "requests.log"

var knownDiagClients = map[string]bool{
	reqdiag.ClientClaudeCode: true, reqdiag.ClientCodex: true, reqdiag.ClientCursor: true,
}

// GetRecentRequestSummaries 返回某客户端最近的失败摘要(新到旧,只读,内存态,重启即清空)。
func (s *ProxyService) GetRecentRequestSummaries(clientID string) []reqdiag.Summary {
	clientID = strings.TrimSpace(clientID)
	if !knownDiagClients[clientID] {
		return []reqdiag.Summary{}
	}
	return reqdiag.Default().Recent(clientID)
}

// startRequestDiagnostics 在启动服务时(应用已运行之后)惰性启动摘要 sink;重复调用无副作用。
func (s *ProxyService) startRequestDiagnostics() {
	s.startRequestDiagnosticsWith(reqdiag.Default(), func(line string) { logger.Errorf("%s", line) })
}

func (s *ProxyService) startRequestDiagnosticsWith(recorder *reqdiag.Recorder, appLog func(string)) {
	recorder.SetSecretSource(s.diagnosticSecrets)
	err := recorder.StartSink(reqdiag.SinkOptions{
		Path: filepath.Join(s.logsRoot, requestsLogFileName), AppLog: appLog,
	})
	if err != nil {
		logger.Errorf("启动请求摘要日志失败(不影响服务): %v", err)
	}
}

// diagnosticSecrets 在 sink 后台 goroutine 与界面读取时调用,不进入请求路径。
func (s *ProxyService) diagnosticSecrets() []string {
	if s == nil || s.backendHost == nil || s.backendHost.ConfigManager() == nil {
		return []string{codexauth.Token()}
	}
	return requestDiagnosticSecrets(s.backendHost.ConfigManager().Current(), codexauth.Token())
}

// requestDiagnosticSecrets 收集配置里的全部 apiKey、自定义头取值与本机 Codex 令牌;
// 空串照收,由 reqdiag.NewRedactor 统一跳过。
func requestDiagnosticSecrets(cfg serverconfig.Config, codexToken string) []string {
	secrets := []string{codexToken}
	for _, provider := range cfg.Providers {
		secrets = append(secrets, provider.APIKey)
		if !provider.CustomHeadersEnabled {
			continue
		}
		var headers map[string]string
		if json.Unmarshal([]byte(provider.CustomHeadersJSON), &headers) == nil {
			for _, value := range headers {
				secrets = append(secrets, value)
			}
		}
	}
	return secrets
}
