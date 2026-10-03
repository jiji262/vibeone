package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// 授权状态取值。
const (
	// StateUnactivated 表示未激活，或短 token 已过期需要重新联网校验。
	StateUnactivated = "unactivated"
	// StateActive 表示授权有效。
	StateActive = "active"
	// StateBlocked 表示凭据被篡改或签名不可信，必须重新输入激活码。
	StateBlocked = "blocked"
)

// verifySoonWindow 是提前提醒「即将需要联网校验」的阈值，属客户端策略，服务端不下发。
const verifySoonWindow = 7 * 24 * time.Hour

// Status 是暴露给界面的授权状态，不含激活码原文以外的任何敏感数据。
type Status struct {
	// State 是当前授权状态：unactivated / active / blocked。
	State string `json:"state"`
	// LicenseKey 是脱敏后的激活码，用于界面展示。
	LicenseKey string `json:"licenseKey"`
	// DeviceID 是服务端派生的设备标识，解绑时使用。
	DeviceID string `json:"deviceId"`
	// VerifiedUntil 是当前短 token 的到期毫秒时间戳，也就是最长离线期限。
	VerifiedUntil int64 `json:"verifiedUntil"`
	// EntitlementExpiresAt 是授权本身的到期时间，0 表示永久。
	EntitlementExpiresAt int64 `json:"entitlementExpiresAt"`
	// LastVerifiedAt 是最近一次成功联网校验的本地时间。
	LastVerifiedAt int64 `json:"lastVerifiedAt"`
	// VerifySoon 表示即将需要联网校验。
	VerifySoon bool `json:"verifySoon"`
	// Error 是最近一次操作的错误提示。
	Error string `json:"error"`
	// Expired 表示授权已到期，需要引导用户续期。
	Expired bool `json:"expired"`
	// RenewalURL 是续期引导页地址，仅在需要续期时非空。
	RenewalURL string `json:"renewalUrl"`
	// Announcement 是服务端下发的应用内公告文案，无公告时为空。
	Announcement string `json:"announcement"`
	// AnnouncementLevel 是公告级别：info 或 warn。
	AnnouncementLevel string `json:"announcementLevel"`
}

// DeviceInfo 描述一台已绑定设备，用于设备数超限时让用户选择解绑。
type DeviceInfo struct {
	DeviceID string `json:"deviceId"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	LastSeen int64  `json:"lastSeen"`
}

// ActivateResult 是激活操作的结果。设备超限时 Devices 非空。
type ActivateResult struct {
	Status  Status       `json:"status"`
	Devices []DeviceInfo `json:"devices,omitempty"`
}

// Manager 持有本机激活凭据，负责激活、心跳续期与离线状态判定。
type Manager struct {
	path       string
	client     *http.Client
	appVersion string

	mu        sync.RWMutex
	stored    *storedLicense
	lastError string
	// serverExpired 记录服务端明确判定的授权到期，本地凭据未过期时也要引导续期。
	serverExpired bool
	// sealBroken 表示本地凭据的本机封装校验失败（异机拷贝或手工改写）。
	sealBroken bool

	heartbeatOnce sync.Once
	stopCh        chan struct{}
	stopOnce      sync.Once

	// revokeHook 在授权于运行期失效（撤销 / 封禁 / 到期）时被调用，
	// 由上层停掉本地代理服务。只在闸门处判一次是不够的：
	// 应用常驻托盘，用户不重启就会一直保持已启动状态。
	revokeHook func()
}

// SetRevokeHook 注册授权运行期失效时的回调。
func (m *Manager) SetRevokeHook(hook func()) {
	m.mu.Lock()
	m.revokeHook = hook
	m.mu.Unlock()
}

// fireRevoke 在授权失效时通知上层停服；回调放到独立 goroutine 里执行，
// 避免上层停服逻辑回头调用本管理器造成死锁。
func (m *Manager) fireRevoke() {
	m.mu.RLock()
	hook := m.revokeHook
	m.mu.RUnlock()
	if hook != nil {
		go hook()
	}
}

// NewManager 构造授权管理器并载入本地凭据；凭据损坏时按未激活处理，不阻断启动。
func NewManager(path string, client *http.Client, appVersion string) *Manager {
	manager := &Manager{
		path:       path,
		client:     client,
		appVersion: strings.TrimSpace(appVersion),
		stopCh:     make(chan struct{}),
	}
	if manager.appVersion == "" {
		manager.appVersion = "0.0.0"
	}
	stored, err := loadStored(path)
	if err != nil {
		manager.lastError = "本地授权凭据读取失败，请重新激活"
	}
	if stored != nil && !verifySeal(stored) {
		// 凭据来自另一台机器，或高水位等未签名字段被手工改写。
		manager.lastError = "授权凭据与本机不匹配，请重新激活"
		manager.sealBroken = true
	}
	manager.stored = stored
	return manager
}

// effectiveNow 取多个时间信号的最大值，使把系统时间往回调无法让过期凭据复活。
func effectiveNow(stored *storedLicense, issuedAt int64) int64 {
	now := time.Now().UnixMilli()
	for _, candidate := range []int64{stored.LastTrustedServerTime, stored.MaxObservedTime, issuedAt} {
		if candidate > now {
			now = candidate
		}
	}
	return now
}

// bumpObserved 推进防回拨高水位，并以短 token 到期时刻封顶，
// 避免把时钟调到很远的未来再调回来会把用户永久锁死。
func bumpObserved(previous, observed, cap int64) int64 {
	next := previous
	if observed > next {
		next = observed
	}
	if cap > 0 && next > cap {
		next = cap
	}
	return next
}

// evaluate 在不联网的情况下判定当前授权状态。
func (m *Manager) evaluate() Status {
	stored := m.stored
	if stored == nil || stored.LongLicense.Payload == "" {
		return Status{State: StateUnactivated, Error: m.lastError}
	}

	if m.sealBroken {
		return Status{State: StateBlocked, Error: "授权凭据与本机不匹配，请重新激活"}
	}
	expiredByServer := m.serverExpired

	long, err := VerifyLong(stored.LongLicense)
	if err != nil {
		return Status{State: StateBlocked, Error: "授权凭据校验失败，请重新输入激活码"}
	}
	short, err := VerifyShort(stored.ShortToken)
	if err != nil {
		return Status{State: StateBlocked, Error: "授权凭据校验失败，请重新输入激活码"}
	}
	if long.KeyID != short.KeyID || long.DeviceID != short.DeviceID {
		return Status{State: StateBlocked, Error: "授权凭据不一致，请重新输入激活码"}
	}

	status := Status{
		LicenseKey:           maskKey(stored.LicenseKey),
		DeviceID:             long.DeviceID,
		VerifiedUntil:        short.ExpiresAt,
		EntitlementExpiresAt: entitlementOf(short, long),
		LastVerifiedAt:       stored.LastHeartbeatAt,
		Error:                m.lastError,
	}

	now := effectiveNow(stored, short.IssuedAt)
	// 授权本身到期（区别于短 token 到期）：再心跳也拿不到新 token，只能续期。
	if expiredByServer || (status.EntitlementExpiresAt > 0 && now >= status.EntitlementExpiresAt) {
		status.State = StateUnactivated
		status.Expired = true
		status.RenewalURL = RenewalURL()
		if status.Error == "" {
			status.Error = "授权已到期，请续期后继续使用"
		}
		return status
	}
	if now >= short.ExpiresAt {
		// 短 token 过期按未激活呈现，但**不清空本地凭据**：
		// 之后任意一次成功心跳即可自动恢复，用户无需重新输入激活码。
		status.State = StateUnactivated
		return status
	}
	status.State = StateActive
	status.VerifySoon = time.UnixMilli(short.ExpiresAt).Sub(time.UnixMilli(now)) <= verifySoonWindow
	return status
}

// entitlementOf 按 short → long 的优先级解析授权到期时间，0 表示永久。
func entitlementOf(short ShortPayload, long LongPayload) int64 {
	if short.EntitlementExpiresAt != nil {
		return *short.EntitlementExpiresAt
	}
	if long.EntitlementExpiresAt != nil {
		return *long.EntitlementExpiresAt
	}
	return 0
}

// maskKey 只保留前缀与末尾 4 位，避免界面与日志泄露完整激活码。
// 入参可能是带连字符的展示形式，也可能是归一化形式。
func maskKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) <= len(KeyPrefix)+4 {
		return trimmed
	}
	return KeyPrefix + "-••••-" + trimmed[len(trimmed)-4:]
}

// Status 返回当前授权状态。
func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.evaluate()
}

// Activated 判断当前是否允许启用本地代理服务。
func (m *Manager) Activated() bool {
	return m.Status().State == StateActive
}

// Activate 用激活码激活本机。
func (m *Manager) Activate(ctx context.Context, rawKey string) (ActivateResult, error) {
	normalized, err := ParseKey(rawKey)
	if err != nil {
		return ActivateResult{}, err
	}

	// 服务端按激活码的展示形式（带连字符）匹配，去连字符的形式会被判为无效，
	// 因此这里统一把归一化结果还原成展示形式再发送。
	displayKey := FormatKey(normalized)

	hostname, _ := os.Hostname()
	body := map[string]any{
		"licenseKey": displayKey,
		"device": map[string]any{
			"fingerprint": Fingerprint(),
			"os":          runtime.GOOS + "-" + runtime.GOARCH,
			"appVersion":  m.appVersion,
			"hostname":    truncate(hostname, 128),
		},
	}

	var response struct {
		LongLicense TokenEnvelope `json:"longLicense"`
		ShortToken  TokenEnvelope `json:"shortToken"`
		ServerTime  int64         `json:"serverTime"`
		Policy      Policy        `json:"policy"`
	}
	apiErr := m.post(ctx, "/activate", body, &response)
	if apiErr != nil {
		if apiErr.Code == "device_limit_reached" {
			return ActivateResult{Status: m.Status(), Devices: apiErr.Devices}, apiErr
		}
		m.setError(apiErr.Error())
		return ActivateResult{Status: m.Status()}, apiErr
	}

	long, err := VerifyLong(response.LongLicense)
	if err != nil {
		m.setError(err.Error())
		return ActivateResult{Status: m.Status()}, err
	}
	short, err := VerifyShort(response.ShortToken)
	if err != nil {
		m.setError(err.Error())
		return ActivateResult{Status: m.Status()}, err
	}
	if long.KeyID != short.KeyID || long.DeviceID != short.DeviceID {
		err := errors.New("服务端返回的凭据不一致")
		m.setError(err.Error())
		return ActivateResult{Status: m.Status()}, err
	}

	now := time.Now().UnixMilli()
	observed := response.ServerTime
	if now > observed {
		observed = now
	}
	stored := &storedLicense{
		LicenseKey:            displayKey,
		LongLicense:           response.LongLicense,
		ShortToken:            response.ShortToken,
		Policy:                response.Policy,
		LastTrustedServerTime: response.ServerTime,
		LastHeartbeatAt:       now,
		MaxObservedTime:       bumpObserved(0, observed, short.ExpiresAt),
	}

	m.mu.Lock()
	m.stored = stored
	m.serverExpired = false
	m.sealBroken = false
	m.lastError = ""
	saveErr := saveStored(m.path, stored)
	if saveErr != nil {
		m.lastError = "授权已通过，但本地保存失败：" + saveErr.Error()
	}
	status := m.evaluate()
	m.mu.Unlock()

	return ActivateResult{Status: status}, nil
}

// Heartbeat 用长期凭据换取新的短 token，同时把服务端侧的续期与撤销同步到本地。
func (m *Manager) Heartbeat(ctx context.Context) (Status, error) {
	m.mu.RLock()
	stored := m.stored
	m.mu.RUnlock()
	if stored == nil || stored.LongLicense.Payload == "" {
		return m.Status(), errors.New("尚未激活")
	}

	body := map[string]any{
		"longLicense": stored.LongLicense,
		"appVersion":  m.appVersion,
		// 一并上送指纹，便于服务端校验续期请求确实来自当初激活的那台机器。
		"device": map[string]any{"fingerprint": Fingerprint()},
	}
	var response struct {
		ShortToken   TokenEnvelope `json:"shortToken"`
		ServerTime   int64         `json:"serverTime"`
		Policy       Policy        `json:"policy"`
		Announcement *struct {
			ID    string `json:"id"`
			Level string `json:"level"`
			Text  string `json:"text"`
		} `json:"announcement"`
	}

	if apiErr := m.post(ctx, "/heartbeat", body, &response); apiErr != nil {
		m.applyHeartbeatFailure(apiErr)
		return m.Status(), apiErr
	}

	short, err := VerifyShort(response.ShortToken)
	if err != nil {
		m.setError(err.Error())
		return m.Status(), err
	}

	now := time.Now().UnixMilli()
	observed := response.ServerTime
	if now > observed {
		observed = now
	}

	m.mu.Lock()
	m.serverExpired = false
	m.sealBroken = false
	if m.stored != nil {
		m.stored.ShortToken = response.ShortToken
		m.stored.Policy = response.Policy
		m.stored.LastTrustedServerTime = response.ServerTime
		m.stored.LastHeartbeatAt = now
		m.stored.MaxObservedTime = bumpObserved(m.stored.MaxObservedTime, observed, short.ExpiresAt)
		_ = saveStored(m.path, m.stored)
	}
	m.lastError = ""
	status := m.evaluate()
	if response.Announcement != nil && strings.TrimSpace(response.Announcement.Text) != "" {
		status.Announcement = response.Announcement.Text
		status.AnnouncementLevel = response.Announcement.Level
	}
	m.mu.Unlock()
	if status.State != StateActive {
		m.fireRevoke()
	}
	return status, nil
}

// applyHeartbeatFailure 按服务端语义决定是清空凭据还是保留等待恢复。
func (m *Manager) applyHeartbeatFailure(apiErr *APIError) {
	switch {
	case apiErr.Status == 410, apiErr.Code == "device_revoked":
		// 凭据已在服务端失效，留着也没用，直接清空回到未激活。
		m.mu.Lock()
		m.stored = nil
		_ = clearStored(m.path)
		m.lastError = apiErr.Error()
		m.mu.Unlock()
		m.fireRevoke()
	case apiErr.Code == "license_expired":
		// 保留凭据但立刻判定为到期，引导用户续期；续期后下次心跳自动恢复，
		// 用户无需重新输入激活码。
		//
		// 这里刻意**不**去推高防回拨高水位：高水位一旦被顶到旧短 token 的到期时刻，
		// 续期后拿到的新 token 若签发时间早于该高水位，会被 effectiveNow 立刻判成过期，
		// 用户明明续了费却仍被挡在门外。到期状态由 serverExpired 单独承载即可。
		m.mu.Lock()
		m.serverExpired = true
		m.lastError = apiErr.Error()
		m.mu.Unlock()
		m.fireRevoke()
	default:
		m.setError(apiErr.Error())
	}
}

// Deactivate 解绑本机设备并清空本地凭据。
// 无论服务端是否成功，本地都会清空——用户意图就是释放本机。
func (m *Manager) Deactivate(ctx context.Context) (Status, error) {
	m.mu.RLock()
	stored := m.stored
	m.mu.RUnlock()

	var apiErr error
	if stored != nil && stored.LongLicense.Payload != "" {
		if long, err := VerifyLong(stored.LongLicense); err == nil {
			body := map[string]any{"licenseKey": stored.LicenseKey, "deviceId": long.DeviceID}
			if e := m.post(ctx, "/deactivate", body, nil); e != nil {
				apiErr = e
			}
		}
	}

	m.mu.Lock()
	m.stored = nil
	_ = clearStored(m.path)
	m.lastError = ""
	status := m.evaluate()
	m.mu.Unlock()
	return status, apiErr
}

// ReleaseDevice 解绑指定设备，用于设备数超限时腾出名额。
func (m *Manager) ReleaseDevice(ctx context.Context, rawKey string, deviceID string) error {
	normalized, err := ParseKey(rawKey)
	if err != nil {
		return err
	}
	if strings.TrimSpace(deviceID) == "" {
		return errors.New("缺少设备标识")
	}
	body := map[string]any{"licenseKey": FormatKey(normalized), "deviceId": strings.TrimSpace(deviceID)}
	if apiErr := m.post(ctx, "/deactivate", body, nil); apiErr != nil {
		return apiErr
	}
	return nil
}

// setError 记录最近一次错误。
func (m *Manager) setError(message string) {
	m.mu.Lock()
	m.lastError = message
	m.mu.Unlock()
}

// StartHeartbeat 启动后台心跳循环：启动即校验一次，之后按服务端策略周期执行。
func (m *Manager) StartHeartbeat() {
	m.heartbeatOnce.Do(func() {
		go m.heartbeatLoop()
	})
}

// Shutdown 停止心跳循环。
func (m *Manager) Shutdown() {
	m.stopOnce.Do(func() { close(m.stopCh) })
}

// heartbeatLoop 周期联网校验；失败按退避重试，成功后回到正常周期。
func (m *Manager) heartbeatLoop() {
	failures := 0
	for {
		m.mu.RLock()
		hasLicense := m.stored != nil && m.stored.LongLicense.Payload != ""
		m.mu.RUnlock()

		if hasLicense {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_, err := m.Heartbeat(ctx)
			cancel()
			if err == nil {
				failures = 0
			} else {
				failures++
			}
		}

		select {
		case <-m.stopCh:
			return
		case <-time.After(m.nextHeartbeatDelay(hasLicense, failures)):
		}
	}
}

// nextHeartbeatDelay 计算下一次心跳的等待时长。
func (m *Manager) nextHeartbeatDelay(hasLicense bool, failures int) time.Duration {
	if !hasLicense {
		// 未激活时低频轮询，等用户完成激活后自然进入正常周期。
		return time.Minute
	}
	if failures > 0 {
		backoff := []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}
		index := failures - 1
		if index >= len(backoff) {
			index = len(backoff) - 1
		}
		return backoff[index]
	}
	m.mu.RLock()
	days := 0
	if m.stored != nil {
		days = m.stored.Policy.HeartbeatDays
	}
	m.mu.RUnlock()
	if days <= 0 {
		days = 6
	}
	return time.Duration(days) * 24 * time.Hour
}

// APIError 是服务端返回的结构化错误。
type APIError struct {
	// Status 是 HTTP 状态码。
	Status int
	// Code 是响应体中的 error 字段。
	Code string
	// Devices 仅在设备数超限时非空。
	Devices []DeviceInfo
	// MinVersion 仅在版本过低时非空。
	MinVersion string
}

// Error 返回面向用户的中文提示。
func (e *APIError) Error() string {
	switch e.Code {
	case "invalid_license":
		return "激活码无效，请检查后重试"
	case "license_revoked":
		return "该激活码已被停用或退款"
	case "license_expired":
		return "激活码已过期，请续期后重试"
	case "device_revoked":
		return "此设备已停用，请联系你购买激活码的渠道"
	case "fingerprint_collision":
		return "这台设备已绑定其它激活码，请先在原激活码上解绑"
	case "ip_blocked":
		return "当前网络受限，请更换网络后重试"
	case "device_limit_reached":
		return "该激活码的设备数已达上限，请先解绑一台设备"
	case "rate_limited":
		return "尝试过于频繁，请一分钟后再试"
	case "upgrade_required":
		if e.MinVersion != "" {
			return "当前版本过低，请升级到 " + e.MinVersion + " 及以上"
		}
		return "当前版本过低，请升级后重试"
	case "project_disabled", "project_not_found":
		return "激活服务暂不可用，请稍后重试"
	case "project_archived":
		return "该产品已下线，请联系客服"
	case "device_not_found":
		return "设备不存在或不属于该激活码"
	case "invalid_signature":
		return "授权校验失败，请重新输入激活码"
	case "network":
		return "无法连接激活服务，请检查网络后重试"
	case "invalid_request":
		return "请求格式错误，请重试"
	default:
		if e.Code != "" {
			return "激活失败：" + e.Code
		}
		return fmt.Sprintf("激活失败（HTTP %d）", e.Status)
	}
}

// post 发送 JSON 请求；成功时把响应解进 out，失败时返回结构化 APIError。
func (m *Manager) post(ctx context.Context, path string, body any, out any) *APIError {
	payload, err := json.Marshal(body)
	if err != nil {
		return &APIError{Code: "invalid_request"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase()+path, bytes.NewReader(payload))
	if err != nil {
		return &APIError{Code: "invalid_request"}
	}
	request.Header.Set("content-type", "application/json")

	response, err := m.client.Do(request)
	if err != nil {
		return &APIError{Code: "network"}
	}
	defer response.Body.Close()

	if response.StatusCode >= 200 && response.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(response.Body).Decode(out); err != nil {
			return &APIError{Status: response.StatusCode, Code: "invalid_response"}
		}
		return nil
	}

	var failure struct {
		Error      string       `json:"error"`
		Devices    []DeviceInfo `json:"devices"`
		MinVersion string       `json:"minVersion"`
	}
	_ = json.NewDecoder(response.Body).Decode(&failure)
	sort.SliceStable(failure.Devices, func(i, j int) bool {
		return failure.Devices[i].LastSeen > failure.Devices[j].LastSeen
	})
	return &APIError{
		Status:     response.StatusCode,
		Code:       failure.Error,
		Devices:    failure.Devices,
		MinVersion: failure.MinVersion,
	}
}

// truncate 按字符截断字符串。
func truncate(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit])
}
