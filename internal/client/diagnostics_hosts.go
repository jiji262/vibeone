package client

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// diagnosticHostMark 是隐藏地址时自由文本里 host 的占位符;结构化的 host= 字段仍写 hidden。
const diagnosticHostMark = "[host]"

// diagnosticHostMask 在隐藏地址时把已知的上游 host 在取值里换成 [host](错误原文、lastError、app.log、监听地址):
// 结构化字段写 hidden 还不够,同一个 host 嵌在连不上上游时的 URL 与 DNS 报错里。hosts 为空即不替换。
// 只作用在取值上,不作用在诊断信息自己写的标签上:渠道 host 可能是 proxy、codex 这类与标签同名的单段名。
type diagnosticHostMask struct {
	hosts []string
}

// newDiagnosticHostMask 收集已知 host:每个渠道的地址与获取模型列表地址,加上最近失败摘要的上游 host。
// 只认这份名单;名单外的地址(出站代理、已删除渠道留在日志里的地址)不受影响,界面文案照此如实写。
// 本机地址不进名单:每台机器上都一样,遮住护不住隐私,却会遮掉监听地址与「本机模型服务连不上」这类事实。
func newDiagnosticHostMask(showHosts bool, cfg serverconfig.Config, failures map[string][]reqdiag.Summary) diagnosticHostMask {
	if showHosts {
		return diagnosticHostMask{}
	}
	hosts := []string{}
	add := func(raw string) {
		if host := hostnameOf(raw); host != "" && !isLocalHostName(host) && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	for _, provider := range cfg.Providers {
		add(provider.BaseURL)
		add(provider.ModelsURL)
	}
	for _, items := range failures {
		for _, item := range items {
			add(item.UpstreamHost)
		}
	}
	// 长的先换:已知的 api.example.com 整个换掉,不会先被 example.com 拆成「api.[host]」。
	slices.SortFunc(hosts, func(a, b string) int { return len(b) - len(a) })
	return diagnosticHostMask{hosts: hosts}
}

// mask 把名单里的 host 换成 [host];调用方先脱敏再 mask、最后才截断(换 host 不能让凭据的精确替换失效,
// 先截断会让跨过边界的 host 留下前缀)。
func (mask diagnosticHostMask) mask(text string) string {
	for _, host := range mask.hosts {
		text = maskHostName(text, host)
	}
	return text
}

// maskHostName 不分大小写地换掉完整出现的 host(host 已是小写):前后紧挨主机名字符的是另一个更长的名字,不换。
// 只折叠 ASCII 大小写,字节偏移与原文一致。
func maskHostName(text, host string) string {
	lower := asciiLower(text)
	var out strings.Builder
	last := 0
	for from := 0; from <= len(lower); {
		index := strings.Index(lower[from:], host)
		if index < 0 {
			break
		}
		start, end := from+index, from+index+len(host)
		if isHostNameByteAt(text, start-1) || isHostNameByteAt(text, end) {
			from = start + 1
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(diagnosticHostMark)
		last, from = end, end
	}
	if out.Len() == 0 {
		return text
	}
	out.WriteString(text[last:])
	return out.String()
}

// hostnameOf 取 URL 或「host[:port]」里的主机名(不含端口、账号与方括号),转成小写;取不到时为空。
func hostnameOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		parsed, err = url.Parse("//" + raw)
	}
	if err != nil {
		return ""
	}
	return asciiLower(parsed.Hostname())
}

// isLocalHostName 判断小写主机名是不是本机地址:localhost、回环(127.0.0.0/8、::1)与未指定地址(0.0.0.0、::)。
func isLocalHostName(host string) bool {
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && (addr.IsLoopback() || addr.IsUnspecified())
}

func asciiLower(text string) string {
	lower := []byte(text)
	for index, char := range lower {
		if 'A' <= char && char <= 'Z' {
			lower[index] = char + ('a' - 'A')
		}
	}
	return string(lower)
}

// isHostNameByteAt 判断 text[index] 是否是主机名字符(ASCII 字母、数字、- 与 _);越界不算。
func isHostNameByteAt(text string, index int) bool {
	if index < 0 || index >= len(text) {
		return false
	}
	char := text[index]
	return 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' || '0' <= char && char <= '9' || char == '-' || char == '_'
}
