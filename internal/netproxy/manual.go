package netproxy

import (
	"errors"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// 全局代理模式。空值等于 system,行为与引入手动代理之前完全一致。
// 优先级:manual / direct(用户在应用里明确选的)> 环境变量 > 系统代理。
// 设置只在启动与保存时由调用方设入内存;快照每秒重建时只读内存,不读盘。
const (
	ModeSystem = "system"
	ModeManual = "manual"
	ModeDirect = "direct"
)

const (
	manualSource      = "manual"
	forcedDirectKey   = "direct|forced"
	forcedDirectDesc  = "source=direct mode=direct"
	defaultProxyProto = "http"
	maxPortNumber     = 65535
)

// Settings 是全局代理设置。URL 只在 Mode 为 manual 时生效;其余模式下保留,方便切回手动时不用重填。
type Settings struct {
	Mode string `json:"mode"`
	URL  string `json:"url,omitempty"`
}

// loopGuardPorts 是 VibeOne 自己在本机监听的端口:18080 MITM、18081 中继、18082 用量接收、18090 backend。
// 代理指向它们会让出站请求绕回自己形成环路。client 包有测试核对它与各监听地址常量一致。
var loopGuardPorts = map[string]bool{"18080": true, "18081": true, "18082": true, "18090": true}

var allowedProxySchemes = map[string]bool{"http": true, "https": true, "socks5": true, "socks5h": true}

// 校验错误直接展示给用户;一律不回显用户输入,免得把账号密码带进界面或日志。
var (
	errUnknownMode       = errors.New("代理模式只能是跟随系统、手动或直连")
	errProxyURLRequired  = errors.New("请填写代理地址，例如 127.0.0.1:7890")
	errProxyURLMalformed = errors.New("代理地址格式不对，例如 http://127.0.0.1:7890")
	errProxyScheme       = errors.New("代理地址只支持 http、https、socks5、socks5h")
	errProxyUserinfo     = errors.New("暂不支持带账号密码的代理地址")
	errProxyExtra        = errors.New("代理地址只写协议、主机和端口，不要带路径或参数")
	errProxyHostPort     = errors.New("代理地址需要写明主机和端口，例如 127.0.0.1:7890")
	errProxySelfLoop     = errors.New("代理地址不能指向 VibeOne 自己在本机监听的端口")
)

// LoopGuardPorts 返回不允许作为本机代理端口的列表(升序),供跨包一致性测试使用。
func LoopGuardPorts() []string {
	ports := make([]string, 0, len(loopGuardPorts))
	for port := range loopGuardPorts {
		ports = append(ports, port)
	}
	sort.Strings(ports)
	return ports
}

// NormalizeSettings 校验并规整设置:模式小写、空值为 system;手动地址规整成「协议://主机:端口」。
func NormalizeSettings(input Settings) (Settings, error) {
	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	if mode == "" {
		mode = ModeSystem
	}
	if mode != ModeSystem && mode != ModeManual && mode != ModeDirect {
		return Settings{}, errUnknownMode
	}
	proxyURL, err := normalizeManualURL(input.URL)
	if mode == ModeManual && err != nil {
		return Settings{}, err
	}
	if err != nil {
		proxyURL = ""
	}
	return Settings{Mode: mode, URL: proxyURL}, nil
}

// SetManualProxy 把设置装进进程级 resolver;选路变化时关闭空闲连接,下一次请求按新设置建连。
func SetManualProxy(settings Settings) error {
	normalized, err := NormalizeSettings(settings)
	if err != nil {
		return err
	}
	defaultResolver.applySettings(normalized)
	return nil
}

// CurrentSettings 返回内存里的当前设置,不读盘。
func CurrentSettings() Settings {
	return defaultResolver.settingsSnapshot()
}

func (resolver *proxyResolver) settingsSnapshot() Settings {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	settings := resolver.settings
	settings.Mode = effectiveMode(settings)
	return settings
}

func (resolver *proxyResolver) applySettings(settings Settings) {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	previous := resolver.settings
	resolver.settings = settings
	if sameRoute(previous, settings) {
		return
	}
	next := buildProxySnapshot(time.Now(), settings)
	if next.key != resolver.snapshot.key {
		logProxySnapshot(next)
		closeIdleProxyConnections()
	}
	resolver.snapshot = next
}

func effectiveMode(settings Settings) string {
	if settings.Mode == "" {
		return ModeSystem
	}
	return settings.Mode
}

// sameRoute 判断两份设置的选路是否相同:跟随系统时记住的地址不参与选路。
func sameRoute(left Settings, right Settings) bool {
	if effectiveMode(left) != effectiveMode(right) {
		return false
	}
	return effectiveMode(left) != ModeManual || left.URL == right.URL
}

func manualSnapshot(now time.Time, proxyURL string) proxySnapshot {
	cfg := httpproxy.Config{HTTPProxy: proxyURL, HTTPSProxy: proxyURL, NoProxy: alwaysNoProxyList}
	return snapshotFromConfig(now, manualSource, cfg, nil, false, false, "")
}

func forcedDirectSnapshot(now time.Time) proxySnapshot {
	return proxySnapshot{
		expiresAt:   now.Add(proxyCacheTTL),
		source:      "direct",
		description: forcedDirectDesc,
		key:         forcedDirectKey,
	}
}

func normalizeManualURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errProxyURLRequired
	}
	if !strings.Contains(raw, "://") {
		raw = defaultProxyProto + "://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errProxyURLMalformed
	}
	scheme := strings.ToLower(parsed.Scheme)
	if !allowedProxySchemes[scheme] {
		return "", errProxyScheme
	}
	if parsed.User != nil {
		return "", errProxyUserinfo
	}
	if hasExtraURLParts(parsed) {
		return "", errProxyExtra
	}
	if err := checkProxyHostPort(parsed.Hostname(), parsed.Port()); err != nil {
		return "", err
	}
	return scheme + "://" + parsed.Host, nil
}

func hasExtraURLParts(parsed *url.URL) bool {
	if parsed.Path != "" && parsed.Path != "/" {
		return true
	}
	return parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != ""
}

func checkProxyHostPort(host string, port string) error {
	number, err := strconv.Atoi(port)
	if host == "" || err != nil || number < 1 || number > maxPortNumber {
		return errProxyHostPort
	}
	if isLocalProxyHost(host) && loopGuardPorts[port] {
		return errProxySelfLoop
	}
	return nil
}

// isLocalProxyHost 判断代理主机是否落在本机:localhost、回环地址,以及连向本机的未指定地址。
func isLocalProxyHost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
