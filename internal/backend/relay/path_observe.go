// path_observe.go 统计受管客户端访问的清单外路径(观察期只记录不拦截),为日后按
// method + 路径收口积累数据。只记 method 与路径模板(ID 类段折叠成 {id}),不记 query、
// 请求头与正文:每种组合进程内只记一行 app.log(入口拦截拒绝的请求不计,与活跃度同口径);
// 诊断摘要另带 unknownPath 标签,可在 requests.log 里逐请求计数(被拒的按分类区分)。
package relay

import "strings"

const (
	// maxPathObservations 限制进程内记录的组合数;模板已折叠 ID 段,上限只防构造路径刷日志。
	maxPathObservations = 64
	// maxTemplateSegments 是路径模板保留的段数,超出部分记为一个 {more}。
	maxTemplateSegments = 8
	// maxTemplateSegmentLength 是原样保留的段的最大字节数,更长的按 ID 处理。
	maxTemplateSegmentLength = 32

	templateIDSegment    = "{id}"
	templateMoreSegment  = "{more}"
	webSocketMethodLabel = "WEBSOCKET"
)

// unknownLabel 是清单外客户端请求的统计标签「METHOD 路径模板」(WebSocket 握手记 WEBSOCKET);
// 清单内请求与非客户端路由返回空串。
func (path relayPath) unknownLabel() string {
	if path.client == "" || path.known {
		return ""
	}
	method := path.method
	if path.websocket {
		method = webSocketMethodLabel
	}
	return method + " " + pathTemplate(path.rest)
}

// pathTemplate 把子路径折成模板:空段、版本段(v1)与不超过 32 字节的小写词原样保留,
// 其余段(含数字、大写、点号、非 ASCII 或控制字符,通常是 ID 或模型名)记为 {id}。
func pathTemplate(rest string) string {
	segments := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	more := len(segments) > maxTemplateSegments
	if more {
		segments = segments[:maxTemplateSegments]
	}
	for index, segment := range segments {
		if !isTemplateWord(segment) {
			segments[index] = templateIDSegment
		}
	}
	if more {
		segments = append(segments, templateMoreSegment)
	}
	return "/" + strings.Join(segments, "/")
}

func isTemplateWord(segment string) bool {
	switch {
	case segment == "":
		return true
	case len(segment) > maxTemplateSegmentLength:
		return false
	case isVersionSegment(segment):
		return true
	}
	return isLowerLetter(rune(segment[0])) && strings.IndexFunc(segment, func(char rune) bool {
		return !isLowerLetter(char) && char != '_' && char != '-'
	}) < 0
}

// isVersionSegment:v 后跟至少一位数字,如 v1、v12。
func isVersionSegment(segment string) bool {
	return len(segment) > 1 && segment[0] == 'v' &&
		strings.IndexFunc(segment[1:], func(char rune) bool { return char < '0' || char > '9' }) < 0
}

// pathObservation 是一条清单外路径观察,整体作去重键。
type pathObservation struct {
	client string
	kind   relayPathKind
	label  string
}

// pathObservations 让每种清单外路径组合在进程内只记一行日志;方法均 nil 安全。
type pathObservations struct {
	once *onceSet[pathObservation]
	logf func(format string, args ...any)
}

func newPathObservations(logf func(format string, args ...any)) *pathObservations {
	return &pathObservations{once: newOnceSet[pathObservation](maxPathObservations), logf: logf}
}

// observe 只处理清单外的客户端请求:组合首次出现时记一行;到上限时记一行提示。
func (observations *pathObservations) observe(path relayPath) {
	if observations == nil {
		return
	}
	label := path.unknownLabel()
	if label == "" {
		return
	}
	first, capped := observations.once.record(pathObservation{client: path.client, kind: path.kind, label: label})
	if capped {
		observations.logf("relay 清单外路径的组合数已达上限 %d,之后的新组合不再记录", maxPathObservations)
	}
	if first {
		observations.logf("relay 清单外路径(观察期只记录不拦截,每种组合只记一次): client=%s kind=%s request=%s",
			path.client, path.kind, label)
	}
}
