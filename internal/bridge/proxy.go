package bridge

import (
	"context"
	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/certs"
	"cursor/internal/client"
	"cursor/internal/mitm"
	"cursor/internal/reqdiag"
	"runtime"
)

// Public DTOs remain in package main for Wails service compatibility.
// ProxyState 定义了当前模块中的 ProxyState 类型。
type ProxyState = client.ProxyState

// UserConfig 定义了当前模块中的 UserConfig 类型。
type UserConfig = client.UserConfig

// ModelAdapterConfig 定义模型测速使用的模型配置结构。
type ModelAdapterConfig = serverconfig.ModelAdapterConfig

// ProviderModelDiscoveryRequest 定义 Provider 模型发现请求。
type ProviderModelDiscoveryRequest = client.ProviderModelDiscoveryRequest

// ProviderModelDiscoveryResult 定义 Provider 模型发现结果。
type ProviderModelDiscoveryResult = client.ProviderModelDiscoveryResult

// ModelAdapterTestResult 定义一次模型测速结果。
type ModelAdapterTestResult = client.ModelAdapterTestResult

// ModelAdapterTestResultsPayload 定义测速结果事件载荷。
type ModelAdapterTestResultsPayload = client.ModelAdapterTestResultsPayload

// ModelCapabilityQuery 是待解析 token 生效值的一条模型。
type ModelCapabilityQuery = client.ModelCapabilityQuery

// ModelCapabilityView 是 Cursor 路径上的 token 生效值与来源。
type ModelCapabilityView = client.ModelCapabilityView

// CursorAccountStatus 是可安全展示给桌面前端的独立 Cursor 账号状态。
type CursorAccountStatus = client.CursorAccountStatus

// ClientUIStatus 是客户端接入界面的安装探测与中继活跃度状态。
type ClientUIStatus = client.ClientUIStatus

// LicenseStatus 是暴露给界面的授权状态。
type LicenseStatus = client.LicenseStatus

// LicenseDeviceInfo 描述一台已绑定设备。
type LicenseDeviceInfo = client.LicenseDeviceInfo

// LicenseActivateRequest 是激活请求。
type LicenseActivateRequest = client.LicenseActivateRequest

// LicenseReleaseRequest 是设备解绑请求。
type LicenseReleaseRequest = client.LicenseReleaseRequest

// LicenseActivateResult 是激活结果。
type LicenseActivateResult = client.LicenseActivateResult

// ClientTakeoverState 是客户端接管状态 DTO。
type ClientTakeoverState = client.ClientTakeoverState

// ClientProviderDraft 是客户端现有配置收录草稿 DTO。
type ClientProviderDraft = client.ClientProviderDraft

// LocalAccountStatus 是本机 Codex/Claude 账号状态 DTO(不含任何令牌原文)。
type LocalAccountStatus = client.LocalAccountStatus

// RequestSummary 是一次请求的诊断摘要 DTO(不含正文与 URL query,错误摘要已脱敏)。
type RequestSummary = reqdiag.Summary

// ProxyService 定义了当前模块中的 ProxyService 类型。
type ProxyService struct {
	// core 表示当前声明中的 core。
	core *client.ProxyService
}

type ProxyServiceOption = client.ProxyServiceOption
type UsageOverlayComposer = client.UsageOverlayComposer

func AttachUsageObserver(observer *relay.UsageObserver) ProxyServiceOption {
	return client.AttachUsageObserver(observer)
}

func AttachUsageOverlay(composer UsageOverlayComposer) ProxyServiceOption {
	return client.AttachUsageOverlay(composer)
}

// NewProxyService 用于处理与 NewProxyService 相关的逻辑。
func NewProxyService(proxy *mitm.ProxyServer, certManager *certs.Manager, caCertPEM []byte, options ...ProxyServiceOption) *ProxyService {
	return &ProxyService{core: client.NewProxyService(proxy, certManager, caCertPEM, options...)}
}

// StartProxy 用于处理与 StartProxy 相关的逻辑。
func (s *ProxyService) StartProxy() (ProxyState, error) {
	return s.core.StartProxy()
}

// StopProxy 用于处理与 StopProxy 相关的逻辑。
func (s *ProxyService) StopProxy() (ProxyState, error) {
	return s.core.StopProxy()
}

// GetState 用于处理与 GetState 相关的逻辑。
func (s *ProxyService) GetState() ProxyState {
	return s.core.GetState()
}

// ClearLastError 用于处理与 ClearLastError 相关的逻辑。
func (s *ProxyService) ClearLastError() ProxyState {
	return s.core.ClearLastError()
}

// SetBaseURL 用于处理与 SetBaseURL 相关的逻辑。
func (s *ProxyService) SetBaseURL(baseURL string) (ProxyState, error) {
	return s.core.SetBaseURL(baseURL)
}

// LoadUserConfig 用于处理与 LoadUserConfig 相关的逻辑。
func (s *ProxyService) LoadUserConfig() (UserConfig, error) {
	return s.core.LoadUserConfig()
}

// SaveUserConfig 用于处理与 SaveUserConfig 相关的逻辑。
func (s *ProxyService) SaveUserConfig(cfg UserConfig) error {
	return s.core.SaveUserConfig(cfg)
}

// GetCursorAccountStatus 返回 VibeOne 独立 Cursor 账号的脱敏状态。
func (s *ProxyService) GetCursorAccountStatus() CursorAccountStatus {
	return s.core.GetCursorAccountStatus()
}

// StartCursorAccountLogin 打开官方浏览器登录并异步等待结果。
func (s *ProxyService) StartCursorAccountLogin() (CursorAccountStatus, error) {
	return s.core.StartCursorAccountLogin()
}

// DisconnectCursorAccount 只断开 VibeOne 自己的账号。
func (s *ProxyService) DisconnectCursorAccount() (CursorAccountStatus, error) {
	return s.core.DisconnectCursorAccount()
}

// TestModelAdapter 用于处理与 TestModelAdapter 相关的逻辑。
func (s *ProxyService) TestModelAdapter(adapter ModelAdapterConfig) (ModelAdapterTestResult, error) {
	return s.core.TestModelAdapter(adapter)
}

// GetModelAdapterTestResults 用于处理与 GetModelAdapterTestResults 相关的逻辑。
func (s *ProxyService) GetModelAdapterTestResults() []ModelAdapterTestResult {
	return s.core.GetModelAdapterTestResults()
}

// DiscoverProviderModels 拉取 Provider 当前可用的模型列表。
func (s *ProxyService) DiscoverProviderModels(req ProviderModelDiscoveryRequest) (ProviderModelDiscoveryResult, error) {
	return s.core.DiscoverProviderModels(req)
}

// ResolveModelCapabilities 返回留空的上下文窗口 / 最大输出在 Cursor 路径上的生效值与来源（纯计算）。
func (s *ProxyService) ResolveModelCapabilities(queries []ModelCapabilityQuery) []ModelCapabilityView {
	return s.core.ResolveModelCapabilities(queries)
}

// GetClientUIStatus 返回客户端接入界面所需的安装探测与中继活跃度。
func (s *ProxyService) GetClientUIStatus() []ClientUIStatus {
	return s.core.GetClientUIStatus()
}

// GetDeviceID 用于处理与 GetDeviceID 相关的逻辑。
func (s *ProxyService) GetDeviceID() (string, error) {
	return s.core.GetDeviceID()
}

// OpenLicenseRenewalPage 在系统浏览器中打开续期引导页。
func (s *ProxyService) OpenLicenseRenewalPage() error {
	return s.core.OpenLicenseRenewalPage()
}

// GetLicenseStatus 返回当前授权状态。
func (s *ProxyService) GetLicenseStatus() (LicenseStatus, error) {
	return s.core.GetLicenseStatus()
}

// ActivateLicense 用激活码激活本机。
func (s *ProxyService) ActivateLicense(req LicenseActivateRequest) (LicenseActivateResult, error) {
	return s.core.ActivateLicense(req)
}

// RefreshLicense 主动发起一次联网校验。
func (s *ProxyService) RefreshLicense() (LicenseStatus, error) {
	return s.core.RefreshLicense()
}

// DeactivateLicense 解绑本机并清空本地凭据。
func (s *ProxyService) DeactivateLicense() (LicenseStatus, error) {
	return s.core.DeactivateLicense()
}

// ReleaseLicenseDevice 解绑指定设备。
func (s *ProxyService) ReleaseLicenseDevice(req LicenseReleaseRequest) (LicenseStatus, error) {
	return s.core.ReleaseLicenseDevice(req)
}

// ClearCursorSettings 用于处理与 ClearCursorSettings 相关的逻辑。
func (s *ProxyService) ClearCursorSettings() error {
	return s.core.ClearCursorSettings()
}

// GetCursorCAStatus 返回 Cursor MITM 根证书在本机的状态。
func (s *ProxyService) GetCursorCAStatus() client.CursorCAStatus {
	return s.core.GetCursorCAStatus()
}

// InstallCursorCA 在用户显式确认后安装本机 CA 并清理残留证书。
func (s *ProxyService) InstallCursorCA() (client.CursorCAStatus, error) {
	return s.core.EnsureCursorCATrust(context.Background())
}

// RemoveCursorCA 移除本机 CA，Cursor 随之回到直连官方。
func (s *ProxyService) RemoveCursorCA() (client.CursorCAStatus, error) {
	return s.core.RemoveCursorCATrust(context.Background())
}

// ShutdownForQuit 用于处理与 ShutdownForQuit 相关的逻辑。
func (s *ProxyService) ShutdownForQuit() {
	s.core.ShutdownForQuit()
}

// IsWindows 用于处理与 IsWindows 相关的逻辑。
func (s *ProxyService) IsWindows() bool {
	return runtime.GOOS == "windows"
}

// ListClientStates 返回全部受管客户端的接管状态。
func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error) {
	return s.core.ListClientStates()
}

// ApplyClientTakeover 对指定客户端执行接管写盘。
func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error) {
	return s.core.ApplyClientTakeover(clientID)
}

// RestoreClientTakeover 恢复原始配置并停用接管。
func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error) {
	return s.core.RestoreClientTakeover(clientID)
}

// RestoreClientTakeoverWithPolicy 停用接管,policy 决定被外部改过的受管项保留(keep-external)还是换回接管前的值(snapshot)。
func (s *ProxyService) RestoreClientTakeoverWithPolicy(clientID string, policy string) (ClientTakeoverState, error) {
	return s.core.RestoreClientTakeoverWithPolicy(clientID, policy)
}

// PreviewClientRestore 预演停用接管会保留下来的外部修改(只读)。
func (s *ProxyService) PreviewClientRestore(clientID string) ([]string, error) {
	return s.core.PreviewClientRestore(clientID)
}

// DetectClientDrift 重新探测指定客户端的接管/漂移状态。
func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error) {
	return s.core.DetectClientDrift(clientID)
}

// ImportClientProviderDraft 读取客户端现有第三方配置草稿(只读)。
func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error) {
	return s.core.ImportClientProviderDraft(clientID)
}

// GetLocalAccountStatus 探测本机 Codex/Claude 账号状态(只读元数据,不含令牌)。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return s.core.GetLocalAccountStatus()
}

// GetRecentRequestSummaries 返回某客户端最近的失败请求摘要(只读,新到旧)。
func (s *ProxyService) GetRecentRequestSummaries(clientID string) []RequestSummary {
	return s.core.GetRecentRequestSummaries(clientID)
}
