package relay

import (
	"mime"
	"net"
	"net/http"
	"strings"
)

// 路由前缀:registerRoutes 与 guard 共用。
const (
	claudeRoutePrefix = "/claude/"
	codexRoutePrefix  = "/codex/"
)

// guard 把请求头归到有限的类别里,观察日志只记类别,不记原值(Origin 只记 scheme)。
const (
	originAbsent  = "absent"
	originNull    = "null"
	originAllowed = "allowed"
	originInvalid = "invalid"
	// originOtherPrefix 前缀其余 scheme,与上面的固定类别区分开。
	originOtherPrefix = "other:"
	// maxSchemeLabelLength 限制记进日志的 scheme 长度,超长记为 invalid。
	maxSchemeLabelLength = 32

	headerAbsent = "absent"
	headerOther  = "other"

	contentJSON      = "json"
	contentTextPlain = "text-plain"
	contentForm      = "form-urlencoded"
	contentMultipart = "multipart"

	hostLoopback = "loopback"
	hostOther    = "other"
	hostEmpty    = "empty"
)

// guardFacts 是一次请求在 guard 眼里的全部事实;字段都是有限类别,可直接作去重键。
type guardFacts struct {
	method        string
	route         string
	origin        string
	originAllowed bool
	fetchSite     string
	contentType   string
	host          string
	websocket     bool
}

func readGuardFacts(r *http.Request) guardFacts {
	origin, allowed := originCategory(r.Header)
	return guardFacts{
		method: methodCategory(r.Method), route: routeCategory(r.URL.Path),
		origin: origin, originAllowed: allowed,
		fetchSite:   fetchSiteCategory(r.Header.Get("Sec-Fetch-Site")),
		contentType: contentTypeCategory(r.Header.Get("Content-Type")),
		host:        hostCategory(r.Host), websocket: isWebSocketUpgrade(r),
	}
}

var knownMethods = map[string]struct{}{
	http.MethodGet: {}, http.MethodHead: {}, http.MethodPost: {}, http.MethodPut: {}, http.MethodPatch: {},
	http.MethodDelete: {}, http.MethodOptions: {}, http.MethodConnect: {}, http.MethodTrace: {},
}

func methodCategory(method string) string {
	if _, ok := knownMethods[method]; ok {
		return method
	}
	return headerOther
}

func routeCategory(path string) string {
	switch {
	case strings.HasPrefix(path, claudeRoutePrefix):
		return "claude"
	case strings.HasPrefix(path, codexRoutePrefix):
		return "codex"
	case path == healthPath:
		return "healthz"
	}
	return headerOther
}

// originCategory 返回 Origin 的类别,以及它是否在 allowedOrigins 里(按值精确匹配)。
func originCategory(header http.Header) (string, bool) {
	value := strings.TrimSpace(header.Get("Origin"))
	if value == "" {
		return originAbsent, false
	}
	if _, ok := allowedOrigins[value]; ok {
		return originAllowed, true
	}
	if strings.EqualFold(value, originNull) {
		return originNull, false
	}
	scheme, _, found := strings.Cut(value, ":")
	scheme = strings.ToLower(scheme)
	if !found || !isValidScheme(scheme) {
		return originInvalid, false
	}
	if scheme == "http" || scheme == "https" {
		return scheme, false
	}
	return originOtherPrefix + scheme, false
}

// isValidScheme 按 RFC 3986:字母开头,其后只有字母、数字、+ - .;且不超过日志长度上限。
// 调用方已转小写。
func isValidScheme(scheme string) bool {
	if scheme == "" || len(scheme) > maxSchemeLabelLength || !isLowerLetter(rune(scheme[0])) {
		return false
	}
	return strings.IndexFunc(scheme, func(char rune) bool { return !isSchemeChar(char) }) < 0
}

func isLowerLetter(char rune) bool { return char >= 'a' && char <= 'z' }

func isSchemeChar(char rune) bool {
	return isLowerLetter(char) || char >= '0' && char <= '9' || strings.ContainsRune("+-.", char)
}

// isWebOrigin:Origin 为 null 或 http/https(规则 c)。白名单里的 Origin 类别是 allowed,不会命中。
func isWebOrigin(origin string) bool {
	return origin == originNull || origin == "http" || origin == "https"
}

var knownFetchSites = map[string]struct{}{"none": {}, "same-origin": {}, "same-site": {}, "cross-site": {}}

func fetchSiteCategory(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return headerAbsent
	}
	if _, ok := knownFetchSites[value]; ok {
		return value
	}
	return headerOther
}

// isCrossSiteFetch:Sec-Fetch-Site 为 cross-site 或 same-site,且 Origin 不在白名单里(规则 b)。
func isCrossSiteFetch(facts guardFacts) bool {
	return !facts.originAllowed && (facts.fetchSite == "cross-site" || facts.fetchSite == "same-site")
}

// isSimpleContentType:CORS 免预检的 text/plain 与表单(规则 d;multipart 只观察)。
func isSimpleContentType(category string) bool {
	return category == contentTextPlain || category == contentForm
}

// contentTypeCategory 按 MIME 本体归类;解析失败时取分号前的部分(与浏览器判定免预检的口径一致)。
func contentTypeCategory(value string) string {
	essence, _, err := mime.ParseMediaType(value)
	if err != nil {
		essence, _, _ = strings.Cut(value, ";")
		essence = strings.ToLower(strings.TrimSpace(essence))
	}
	switch {
	case essence == "":
		return headerAbsent
	case essence == "text/plain":
		return contentTextPlain
	case essence == "application/x-www-form-urlencoded":
		return contentForm
	case essence == "multipart/form-data":
		return contentMultipart
	case essence == "application/json" || strings.HasSuffix(essence, "+json"):
		return contentJSON
	}
	return headerOther
}

func hostCategory(hostport string) string {
	if hostport == "" {
		return hostEmpty
	}
	if isLoopbackHostname(hostnameOf(hostport)) {
		return hostLoopback
	}
	return hostOther
}

// isLoopbackListenAddr 判定实际监听地址是否回环;0.0.0.0、:: 与空主机都不算。
func isLoopbackListenAddr(listenAddr string) bool {
	return isLoopbackHostname(hostnameOf(listenAddr))
}

func hostnameOf(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
}

// isLoopbackHostname:127.0.0.0/8、::1 或 localhost。
func isLoopbackHostname(name string) bool {
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}
