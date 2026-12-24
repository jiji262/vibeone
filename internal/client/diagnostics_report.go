package client

import (
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
	"cursor/internal/reqdiag"
	"cursor/internal/usage"
)

// DiagnosticReportOptions 是生成诊断信息的选项。
type DiagnosticReportOptions struct {
	// ShowHosts 为真时,配置形态与请求摘要保留上游 host(仍不含路径与 query)。默认隐藏:host 字段写 hidden,
	// 已知 host 在全文(含错误原文与 app.log)换成 [host],见 diagnostics_hosts.go。
	ShowHosts bool `json:"showHosts,omitempty"`
}

// DiagnosticReport 是一份可预览的诊断信息全文:界面先完整展示,用户看过后再复制或另存。
type DiagnosticReport struct {
	ID          string `json:"id"`
	Text        string `json:"text"`
	GeneratedAt string `json:"generatedAt"`
}

// DiagnosticReportSaveOptions 指定另存哪一份已经预览过的诊断信息。
type DiagnosticReportSaveOptions struct {
	ReportID string `json:"reportId"`
}

const (
	diagnosticFilePrefix     = "vibeone-diagnostics-"
	diagnosticFileTimeLayout = "20060102-150405"
)

var (
	errDiagnosticReportNotPreviewed = errors.New("这份诊断信息不是最近一次预览的内容，请重新生成预览后再保存")
	errDiagnosticConfigUnavailable  = errors.New("config is not loaded")
	errDiagnosticUsageNotAttached   = errors.New("usage service is not attached")
)

// diagnosticsState 持有诊断信息的外部依赖,以及最近一次生成、已交给界面预览的那一份。
type diagnosticsState struct {
	mu          sync.Mutex
	usageHealth func() (usage.Health, error)
	last        *DiagnosticReport
}

// AttachDiagnosticsUsageHealth 注入用量 health 的读取方式;不注入时诊断信息如实写「不可用」。
func AttachDiagnosticsUsageHealth(read func() (usage.Health, error)) ProxyServiceOption {
	return func(service *ProxyService) {
		service.diagnostics.mu.Lock()
		service.diagnostics.usageHealth = read
		service.diagnostics.mu.Unlock()
	}
}

// BuildDiagnosticReport 在本机生成一份只含元数据的诊断信息,全文逐行过脱敏器。
// 只读:不写任何文件、不发任何请求;结果留在内存里,供随后的另存使用。
func (s *ProxyService) BuildDiagnosticReport(options DiagnosticReportOptions) (DiagnosticReport, error) {
	return s.buildDiagnosticReport(options, reqdiag.Default())
}

// buildDiagnosticReport 从给定 Recorder 取最近失败与它记住的旧秘密;测试用独立 Recorder 避免进程级状态串扰。
func (s *ProxyService) buildDiagnosticReport(options DiagnosticReportOptions, recorder *reqdiag.Recorder) (DiagnosticReport, error) {
	now := time.Now()
	cfg, cfgErr := s.diagnosticConfig()
	failures := recentFailuresUntruncated(recorder)
	legacy, logSafe := legacyReportSecrets()
	builder := &diagnosticBuilder{showHosts: options.ShowHosts, redactor: s.diagnosticRedactor(cfg, recorder, legacy),
		hosts: newDiagnosticHostMask(options.ShowHosts, cfg, failures)}
	builder.writeHeader(now)
	builder.writeApp()
	builder.writeService(s.GetState(), cfg)
	builder.writeConfig(cfg, cfgErr)
	builder.writeFailures(failures)
	builder.writeUsage(s.diagnosticUsageHealth())
	builder.writeCert(s.GetCursorCAStatus())
	if logSafe {
		builder.writeAppLog(s.diagnosticAppLogPath())
	} else {
		builder.section("app.log")
		builder.line("omitted: legacy log redaction unavailable")
	}
	report := DiagnosticReport{ID: rand.Text(), Text: builder.redactedText(), GeneratedAt: now.UTC().Format(time.RFC3339)}
	s.diagnostics.mu.Lock()
	s.diagnostics.last = &report
	s.diagnostics.mu.Unlock()
	return report, nil
}

// SaveDiagnosticReport 把最近一次预览的诊断信息另存到用户在系统保存框里选的位置(0600)。
// 只接受最近一次预览的 ID,保存的内容与预览逐字节一致;路径只来自 Go 侧保存框,取消时不写任何文件。
func (s *ProxyService) SaveDiagnosticReport(options DiagnosticReportSaveOptions) (string, error) {
	report, ok := s.previewedDiagnosticReport(options.ReportID)
	if !ok {
		return "", errDiagnosticReportNotPreviewed
	}
	path, err := promptSavePath(saveDialogRequest{Filename: diagnosticReportFilename(report)})
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	if err := writeOwnerOnlyFile(path, []byte(report.Text)); err != nil {
		return "", fmt.Errorf("写入诊断信息失败: %w", err)
	}
	logger.Infof("诊断信息已另存")
	return path, nil
}

// recentFailuresUntruncated 按工具取最近失败;错误原文不截到 200 字:诊断信息还要补自己的秘密来源与 host 替换,
// 先截断的话,只有诊断信息认得的片段跨过截断边界会留下前缀。
func recentFailuresUntruncated(recorder *reqdiag.Recorder) map[string][]reqdiag.Summary {
	failures := make(map[string][]reqdiag.Summary, len(diagnosticClients))
	for _, client := range diagnosticClients {
		failures[client] = recorder.RecentUntruncated(client)
	}
	return failures
}

func (s *ProxyService) previewedDiagnosticReport(id string) (DiagnosticReport, bool) {
	s.diagnostics.mu.Lock()
	defer s.diagnostics.mu.Unlock()
	last := s.diagnostics.last
	if last == nil || strings.TrimSpace(id) == "" || last.ID != id {
		return DiagnosticReport{}, false
	}
	return *last, true
}

func diagnosticReportFilename(report DiagnosticReport) string {
	generated, err := time.Parse(time.RFC3339, report.GeneratedAt)
	if err != nil {
		generated = time.Now()
	}
	return diagnosticFilePrefix + generated.Local().Format(diagnosticFileTimeLayout) + ".txt"
}

// diagnosticAppLogPath 返回 app.log 路径;日志目录未知(零值 ProxyService)时为空串,读不到即如实写 not found,
// 不回退成当前目录下的 app.log。
func (s *ProxyService) diagnosticAppLogPath() string {
	if strings.TrimSpace(s.logsRoot) == "" {
		return ""
	}
	return filepath.Join(s.logsRoot, diagnosticAppLogName)
}

// diagnosticConfig 读内存里的当前配置,不走 LoadUserConfig(它会在文件缺失或需要规整时写盘)。
func (s *ProxyService) diagnosticConfig() (serverconfig.Config, error) {
	if s.backendHost == nil || s.backendHost.ConfigManager() == nil {
		return serverconfig.Config{}, errDiagnosticConfigUnavailable
	}
	return s.backendHost.ConfigManager().Current(), nil
}

func (s *ProxyService) diagnosticUsageHealth() (usage.Health, error) {
	s.diagnostics.mu.Lock()
	read := s.diagnostics.usageHealth
	s.diagnostics.mu.Unlock()
	if read == nil {
		return usage.Health{}, errDiagnosticUsageNotAttached
	}
	return read()
}
