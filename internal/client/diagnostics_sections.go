package client

import (
	"errors"
	"fmt"
	"io/fs"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/buildinfo"
	"cursor/internal/reqdiag"
	"cursor/internal/usage"
)

const (
	diagnosticNone       = "-"
	diagnosticHiddenHost = "hidden"
	diagnosticNote       = "note: review before sharing; it may contain project paths and model names. " +
		"Redaction is best-effort and not guaranteed to be complete. VibeOne does not send this report anywhere."
	diagnosticHostsHidden = diagnosticHiddenHost + " (hosts of configured providers and of recent failed requests are replaced with " +
		diagnosticHostMark + " throughout, log lines included; " +
		"local addresses such as 127.0.0.1 and localhost, and other addresses, are kept)"
)

// diagnosticBuilder 拼诊断信息全文。自由文本字段先脱敏、换 host 再加引号(引号转义会让精确替换对不上),
// 收尾时全文再逐行过一遍脱敏器,结构化字段漏掉的秘密都在那里兜住。host 只在写入取值时换(引号值、监听地址、
// app.log 行),收尾不再整行换:渠道 host 是 proxy、codex 这类单段名时,整行换会把诊断信息自己的标签一起换掉。
type diagnosticBuilder struct {
	text      strings.Builder
	showHosts bool
	redactor  *reqdiag.Redactor
	hosts     diagnosticHostMask
}

func (b *diagnosticBuilder) line(format string, args ...any) {
	fmt.Fprintf(&b.text, format, args...)
	b.text.WriteByte('\n')
}

func (b *diagnosticBuilder) section(name string) {
	b.text.WriteString("\n[" + name + "]\n")
}

// scrub 先脱敏再换 host:host 先换掉会让嵌着 host 的凭据对不上精确替换。不截断,截断只在 redactedText 里做。
func (b *diagnosticBuilder) scrub(value string) string {
	return b.hosts.mask(maskLegacyKeys(b.redactor.Scrub(value)))
}

// quoted 脱敏、换 host 后再转义成一行带引号的值。
func (b *diagnosticBuilder) quoted(value string) string {
	return strconv.Quote(b.scrub(value))
}

// redactedText 把全文逐行脱敏,最后才按行截断:先截断会让跨过边界的秘密留下前缀(host 在写入时已换过)。
func (b *diagnosticBuilder) redactedText() string {
	lines := strings.Split(strings.TrimRight(b.text.String(), "\n"), "\n")
	for index, line := range lines {
		lines[index] = reqdiag.TruncateRunes(maskLegacyKeys(b.redactor.Scrub(line)), diagnosticLineMaxRunes)
	}
	return strings.Join(lines, "\n") + "\n"
}

func (b *diagnosticBuilder) writeHeader(now time.Time) {
	hosts := diagnosticHostsHidden
	if b.showHosts {
		hosts = "shown"
	}
	b.line("VibeOne diagnostic report")
	b.line("generated: %s", now.UTC().Format(time.RFC3339))
	b.line("hosts: %s", hosts)
	b.line("%s", diagnosticNote)
}

func (b *diagnosticBuilder) writeApp() {
	b.section("app")
	b.line("version: %s", orNone(buildinfo.CurrentVersion()))
	b.line("os: %s/%s", goruntime.GOOS, goruntime.GOARCH)
}

func (b *diagnosticBuilder) writeService(state ProxyState, cfg serverconfig.Config) {
	b.section("service")
	b.line("proxy: running=%t listen=%s", state.ProxyRunning, b.address(state.ProxyListenAddr))
	b.line("backend: running=%t listen=%s", state.BackendRunning, b.address(state.BackendListenAddr))
	b.line("relay: running=%t listen=%s", state.RelayRunning, b.address(state.RelayListenAddr))
	b.line("configured: proxy=%s backend=%s relay=%s",
		b.address(cfg.ProxyListenAddr), b.address(cfg.BackendListenAddr), b.address(cfg.RelayListenAddr))
	outbound := fmt.Sprintf("outbound proxy: source=%s active=%t", orNone(state.NetProxySource), state.NetProxyActive)
	if b.showHosts && state.NetProxyDescription != "" {
		outbound += " detail=" + b.quoted(state.NetProxyDescription)
	}
	b.line("%s", outbound)
	if state.LastError != "" {
		b.line("last_error=%s", b.quoted(state.LastError))
	}
	if state.ConfigDegraded {
		b.line("config: degraded error=%s", b.quoted(state.ConfigError))
	} else {
		b.line("config: ok")
	}
}

// writeFailures 写出各工具最近的失败;failures 来自 recentFailuresUntruncated,错误原文没截断过。
func (b *diagnosticBuilder) writeFailures(failures map[string][]reqdiag.Summary) {
	b.section("recent failures")
	for _, client := range diagnosticClients {
		items := failures[client]
		label := client
		if client == reqdiag.ClientCursor {
			label = "Grok Build"
		}
		b.line("%s: %d", label, len(items))
		for _, item := range items {
			b.line("  %s", b.summaryLine(item))
		}
	}
}

func (b *diagnosticBuilder) summaryLine(item reqdiag.Summary) string {
	parts := []string{item.At.UTC().Format(time.RFC3339), fmt.Sprintf("status=%d", item.Status), "class=" + string(item.Class)}
	parts = b.appendField(parts, "origin", string(item.Origin))
	parts = b.appendField(parts, "route", item.Route)
	parts = b.appendField(parts, "requestId", item.RequestID)
	parts = b.appendField(parts, "tier", item.Tier)
	parts = b.appendField(parts, "provider", item.ProviderID)
	parts = b.appendField(parts, "channel", item.ChannelID)
	if item.UpstreamHost != "" {
		parts = append(parts, "host="+b.hostValue(item.UpstreamHost))
	}
	parts = b.appendField(parts, "model", item.Model)
	parts = append(parts, fmt.Sprintf("ttfb_ms=%d total_ms=%d bytes_out=%d stream=%t",
		item.TTFBMs, item.TotalMs, item.BytesOut, item.Stream))
	parts = b.appendField(parts, "unknownPath", item.UnknownPath)
	return strings.Join(b.appendField(parts, "error", item.Error), " ")
}

// appendField 只追加非空字段;取值来自客户端或上游,一律脱敏后加引号。
func (b *diagnosticBuilder) appendField(parts []string, key, value string) []string {
	if value == "" {
		return parts
	}
	return append(parts, key+"="+b.quoted(value))
}

func (b *diagnosticBuilder) writeUsage(health usage.Health, err error) {
	b.section("usage")
	if err != nil {
		b.line("unavailable: %s", b.quoted(err.Error()))
		return
	}
	b.line("agent: running=%t last_error=%s", health.Agent.Running, b.quoted(health.Agent.LastError))
	for _, source := range health.Sources {
		if source.LastError != "" {
			b.line("source %s: status=%s last_error=%s", orNone(source.SourceID), orNone(string(source.Status)), b.quoted(source.LastError))
		}
	}
}

func (b *diagnosticBuilder) writeCert(status CursorCAStatus) {
	b.section("Grok Build certificate")
	b.line("state=%s platform=%s supported=%t trusted=%t probe_failed=%t orphans=%d legacy_shared=%d not_after=%s",
		orNone(string(status.State)), orNone(status.Platform), status.Supported, status.Trusted, status.ProbeFailed,
		len(status.Orphans), len(status.LegacyShared), orNone(status.NotAfter))
	if status.LastError != "" {
		b.line("last_error=%s", b.quoted(status.LastError))
	}
}

// writeAppLog 附上 app.log 末尾;每一行在 redactedText 里过脱敏器(日志可能早已记下未脱敏的上游错误体)。
func (b *diagnosticBuilder) writeAppLog(path string) {
	b.section("app.log")
	lines, err := tailLogLines(path, diagnosticLogTailLines, diagnosticLogTailMaxBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		b.line("not found")
	case err != nil:
		b.line("unavailable: %s", b.quoted(err.Error()))
	case len(lines) == 0:
		b.line("empty")
	default:
		b.line("last %d lines:", len(lines))
		for _, line := range lines {
			b.line("%s", b.scrub(strings.TrimRight(line, "\r")))
		}
	}
}

// address 写监听地址:默认的本机地址原样保留;监听在与某个渠道相同的地址上时照样换成 [host]。
func (b *diagnosticBuilder) address(value string) string {
	return b.scrub(orNone(value))
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return diagnosticNone
	}
	return value
}
