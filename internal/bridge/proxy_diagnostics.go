package bridge

import (
	"cursor/internal/client"
	"cursor/internal/usage"
)

// RecentRequestQuery 是诊断抽屉「最近失败」的筛选条件(工具与状态码分组)。
type RecentRequestQuery = client.RecentRequestQuery

// DiagnosticReportOptions 是生成诊断信息的选项(默认隐藏上游地址)。
type DiagnosticReportOptions = client.DiagnosticReportOptions

// DiagnosticReport 是可预览的诊断信息全文(已脱敏,只含元数据)。
type DiagnosticReport = client.DiagnosticReport

// DiagnosticReportSaveOptions 指定另存哪一份已预览的诊断信息。
type DiagnosticReportSaveOptions = client.DiagnosticReportSaveOptions

// AttachDiagnosticsUsageHealth 注入诊断信息读取用量 health 的方式;不新增 Wails 方法。
func AttachDiagnosticsUsageHealth(read func() (usage.Health, error)) ProxyServiceOption {
	return client.AttachDiagnosticsUsageHealth(read)
}

// ListRecentRequestSummaries 在后端整个环形缓冲上按工具与状态码筛选最近失败(新到旧,已脱敏)。
func (s *ProxyService) ListRecentRequestSummaries(query RecentRequestQuery) []RequestSummary {
	return s.core.ListRecentRequestSummaries(query)
}

// BuildDiagnosticReport 在本机生成可预览的脱敏诊断信息;不写文件、不发请求。
func (s *ProxyService) BuildDiagnosticReport(options DiagnosticReportOptions) (DiagnosticReport, error) {
	return s.core.BuildDiagnosticReport(options)
}

// SaveDiagnosticReport 把最近一次预览的诊断信息另存到系统保存框选定的位置;取消时返回空串且不写文件。
func (s *ProxyService) SaveDiagnosticReport(options DiagnosticReportSaveOptions) (string, error) {
	return s.core.SaveDiagnosticReport(options)
}
