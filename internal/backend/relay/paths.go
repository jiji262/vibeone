// paths.go 是 relay 对请求路径的唯一判据:属于哪个客户端路由、去掉前缀后的子路径、
// 端点类别与形态、method + 子路径是否在已知清单内。guard、诊断摘要、转发与用量捕获
// 都只经这里判路径,不各自比较前缀或截取子路径(TestRelayRoutePrefixesOnlyInPathsGo 守住)。
// 观察期只统计清单外的路径(path_observe.go),不拦截任何路径。
package relay

import (
	"net/http"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// 客户端路由:registerRoutes 挂 *RoutePrefix,子路径是去掉 *RouteRoot 之后的部分。
const (
	claudeRouteRoot   = "/claude"
	codexRouteRoot    = "/codex"
	claudeRoutePrefix = claudeRouteRoot + "/"
	codexRoutePrefix  = codexRouteRoot + "/"
)

// relayPathKind 是客户端子路径的端点类别。
type relayPathKind string

const (
	pathCompletion  relayPathKind = "completion"
	pathCountTokens relayPathKind = "count_tokens"
	pathModels      relayPathKind = "models"
	pathOther       relayPathKind = "other"
)

// 端点子路径;OpenAI 两种形态同时是 incomingOpenAIShape 的取值。
const (
	anthropicMessagesPath = "/v1/messages"
	countTokensPath       = anthropicMessagesPath + "/count_tokens"
	modelsPath            = "/v1/models"
	openAIResponsesPath   = "/v1/responses"
	openAIChatPath        = "/v1/chat/completions"
)

// relayPath 是一次请求在 relay 眼里的路径事实;非客户端路由的 client 与 rest 为空。
type relayPath struct {
	client string
	// method 是 methodCategory 归类后的 method(非标准 method 记为 other)。
	method    string
	websocket bool
	rest      string
	kind      relayPathKind
	// known:method + 子路径(+是否 WebSocket)在 knownRelayPaths 里。
	known bool
	// shape 是 Codex 补全请求的 OpenAI 端点形态(incomingOpenAIShape),其余为空。
	shape string
	// anthropicTuning:Claude 子路径以 /v1/messages 结尾时应用渠道调参。比 kind 宽也比 kind 窄
	// (认 /x/v1/messages、不认 /v1/messages/),是收口前的既有判据,保留不改以免改变转发行为。
	anthropicTuning bool
}

// relayPathKey 是已知清单的键:客户端、method、子路径(精确匹配)与是否 WebSocket。
type relayPathKey struct {
	client, method, rest string
	websocket            bool
}

// knownRelayPaths 是受管客户端已知会访问的请求(Claude Code 的 ANTHROPIC_BASE_URL 指向 /claude,
// Codex 的 base_url 指向 /codex/v1)。观察期只用来统计清单外的路径,不拦截;只读。
var knownRelayPaths = map[relayPathKey]struct{}{
	{serverconfig.ClientClaudeCode, http.MethodPost, anthropicMessagesPath, false}: {},
	{serverconfig.ClientClaudeCode, http.MethodPost, countTokensPath, false}:       {},
	{serverconfig.ClientClaudeCode, http.MethodGet, modelsPath, false}:             {},
	{serverconfig.ClientCodex, http.MethodPost, openAIResponsesPath, false}:        {},
	{serverconfig.ClientCodex, http.MethodPost, openAIChatPath, false}:             {},
	{serverconfig.ClientCodex, http.MethodGet, modelsPath, false}:                  {},
	{serverconfig.ClientCodex, http.MethodGet, openAIResponsesPath, true}:          {},
}

func requestRelayPath(request *http.Request) relayPath {
	return relayManagedPath(request.Method, request.URL.Path, isWebSocketUpgrade(request))
}

func relayManagedPath(method, urlPath string, websocket bool) relayPath {
	path := relayPath{client: relayRouteClient(urlPath), method: methodCategory(method), websocket: websocket, kind: pathOther}
	switch path.client {
	case serverconfig.ClientClaudeCode:
		path.rest = strings.TrimPrefix(urlPath, claudeRouteRoot)
		path.kind = claudePathKind(path.rest)
		path.anthropicTuning = strings.HasSuffix(path.rest, anthropicMessagesPath)
	case serverconfig.ClientCodex:
		path.rest = strings.TrimPrefix(urlPath, codexRouteRoot)
		path.shape = incomingOpenAIShape(path.rest)
		path.kind = codexPathKind(path.rest, path.shape)
	default:
		return path
	}
	_, path.known = knownRelayPaths[relayPathKey{path.client, path.method, path.rest, websocket}]
	return path
}

// relayRouteClient 按路由前缀给出客户端;非客户端路由返回空串。
func relayRouteClient(urlPath string) string {
	switch {
	case strings.HasPrefix(urlPath, claudeRoutePrefix):
		return serverconfig.ClientClaudeCode
	case strings.HasPrefix(urlPath, codexRoutePrefix):
		return serverconfig.ClientCodex
	}
	return ""
}

// claudePathKind 去掉一个尾斜杠后比较(与收口前补帧判据一致)。
func claudePathKind(rest string) relayPathKind {
	switch strings.TrimSuffix(rest, "/") {
	case anthropicMessagesPath:
		return pathCompletion
	case countTokensPath:
		return pathCountTokens
	case modelsPath:
		return pathModels
	}
	return pathOther
}

// codexPathKind:有端点形态即补全(后缀判定,与转发一致);去掉全部尾斜杠后比较模型列表。
func codexPathKind(rest, shape string) relayPathKind {
	switch {
	case shape != "":
		return pathCompletion
	case strings.TrimRight(rest, "/") == modelsPath:
		return pathModels
	}
	return pathOther
}

// incomingOpenAIShape 判断请求路径的端点形态;非补全类路径返回空串走透传。
func incomingOpenAIShape(rest string) string {
	trimmed := strings.TrimRight(rest, "/")
	switch {
	case strings.HasSuffix(trimmed, "/responses"):
		return openAIResponsesPath
	case strings.HasSuffix(trimmed, "/chat/completions"):
		return openAIChatPath
	default:
		return ""
	}
}

// failureShape 是流中途失败时可补的终止错误帧形态:Claude 只有 /v1/messages,
// Codex 按端点形态;其余路径返回零值(只能中断连接)。
func (path relayPath) failureShape() streamFailureShape {
	if path.client == serverconfig.ClientClaudeCode {
		if path.kind == pathCompletion {
			return anthropicFailureFrame
		}
		return noFailureFrame
	}
	return openAIFailureShape(path.shape)
}
