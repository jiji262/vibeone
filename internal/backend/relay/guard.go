// guard.go 是本机中继入口的跨站防护。guard 包在 Start 使用的根 Handler 上(不包 host.mux),
// 之后新增的路由自动受保护;InProcessHealthCheck 仍直调 host.mux。
// 判据只看请求头,命中任一规则即视为浏览器或网页上下文发来的请求:
//   - a) method 为 OPTIONS(CORS 预检);
//   - b) Sec-Fetch-Site 为 cross-site 或 same-site(none、same-origin 放行);
//   - c) Origin 为 null 或 http/https(app://、file:// 等网页伪造不了的 scheme 放行);
//   - d) Content-Type 为 text/plain 或表单(CORS 免预检类型;multipart 只观察);
//   - e) 监听在回环地址时,Host 主机名不是回环(防 DNS rebinding;端口不比,空 Host 放行)。
//
// 保守模式只记录不拦截:每种请求头组合进程内只记一行 app.log(见 guard_observe.go)。
package relay

import (
	"net/http"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// crossSiteBlockingEnabled 决定命中规则的请求是否返回 403。保守模式为 false:只记录不拦截。
// 放开条件:拿到 Claude Desktop(含 Cowork)与 VSCode 扩展的真实请求头分布,确认不会误拒
// (必要时先把它们的 Origin 加进 allowedOrigins),并把真机结果写进提交说明。
const crossSiteBlockingEnabled = false

// allowedOrigins 按值精确放行的 Origin(免规则 b、c),初始为空,待真机抓包后补;只读。
var allowedOrigins = map[string]struct{}{}

// crossSiteRejectDetail 是拒绝时写进错误 message 的原因。
const crossSiteRejectDetail = "已拒绝浏览器跨站请求"

// guardRule 是命中的规则名,写进观察日志与拒绝原因。
type guardRule string

const (
	ruleNone          guardRule = "none"
	ruleOptions       guardRule = "a_options"
	ruleFetchSite     guardRule = "b_sec_fetch_site"
	ruleOrigin        guardRule = "c_origin"
	ruleSimpleContent guardRule = "d_content_type"
	ruleMultipart     guardRule = "d_multipart_observe"
	ruleHost          guardRule = "e_host"
)

type relayGuard struct {
	host      *Host
	next      http.Handler
	checkHost bool
	block     bool
}

// serverHandler 返回监听入口用的根 Handler;listenAddr 是实际监听地址,决定是否校验 Host。
func (host *Host) serverHandler(listenAddr string) http.Handler {
	checkHost := isLoopbackListenAddr(listenAddr)
	if !checkHost {
		host.guardLog.warnf("relay 监听在非回环地址 %s,入口防护跳过 Host 校验(规则 e)", listenAddr)
	}
	return &relayGuard{host: host, next: host.mux, checkHost: checkHost,
		block: crossSiteBlockingEnabled || host.crossSiteBlockingOverride}
}

func (guard *relayGuard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	facts := readGuardFacts(r)
	rule, blocking := guard.verdict(facts)
	blocked := blocking && guard.block
	guard.host.guardLog.observe(guardObservation{facts: facts, rule: rule, blocked: blocked})
	if blocked {
		guard.reject(w, r, rule)
		return
	}
	guard.next.ServeHTTP(w, r)
}

// verdict 按 a→e 的顺序返回第一条拦截规则;都不命中时,multipart 记为只观察。
func (guard *relayGuard) verdict(facts guardFacts) (guardRule, bool) {
	switch {
	case facts.method == http.MethodOptions:
		return ruleOptions, true
	case isCrossSiteFetch(facts):
		return ruleFetchSite, true
	case isWebOrigin(facts.origin):
		return ruleOrigin, true
	case isSimpleContentType(facts.contentType):
		return ruleSimpleContent, true
	case guard.checkHost && facts.host == hostOther:
		return ruleHost, true
	case facts.contentType == contentMultipart:
		return ruleMultipart, false
	}
	return ruleNone, false
}

// reject 用自造错误写入器回 403(客户端协议形状),不进入路由、不注入凭据、不计活跃度。
// 客户端路由记一条诊断摘要;其他路径没有对应客户端,不记。
func (guard *relayGuard) reject(w http.ResponseWriter, r *http.Request, rule guardRule) {
	failure := selfError{class: reqdiag.ClassRequestRejected, status: http.StatusForbidden,
		detail: crossSiteRejectDetail + "，规则 " + string(rule)}
	client, shape := guardClientShape(r.URL.Path)
	if client == "" {
		writeSelfError(w, shape, failure)
		return
	}
	diag := guard.host.beginDiag(w, r, client)
	defer diag.finish()
	writeSelfError(diag, shape, failure)
}

// guardClientShape 按路由前缀给出客户端与错误体形状;非客户端路由用 Anthropic 形状。
func guardClientShape(path string) (string, errorShape) {
	switch {
	case strings.HasPrefix(path, codexRoutePrefix):
		return serverconfig.ClientCodex, openAIErrorShape
	case strings.HasPrefix(path, claudeRoutePrefix):
		return serverconfig.ClientClaudeCode, anthropicErrorShape
	}
	return "", anthropicErrorShape
}
