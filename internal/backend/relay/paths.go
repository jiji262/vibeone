// paths.go 是 relay 对请求路径的唯一判据:属于哪个客户端路由、去掉前缀后的子路径、
// 端点类别与形态。guard、诊断摘要、转发与用量捕获都只经这里判路径,不各自比较前缀
// 或截取子路径(TestRelayRoutePrefixesOnlyInPathsGo 守住)。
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

// 端点子路径(去掉尾斜杠后比较)。
const (
	anthropicMessagesPath = "/v1/messages"
	countTokensPath       = anthropicMessagesPath + "/count_tokens"
	modelsPath            = "/v1/models"
)

// relayPath 是一次请求在 relay 眼里的路径事实;非客户端路由的 client 与 rest 为空。
type relayPath struct {
	client string
	rest   string
	kind   relayPathKind
	// shape 是 Codex 补全请求的 OpenAI 端点形态(incomingOpenAIShape),其余为空。
	shape string
	// anthropicTuning:Claude 子路径以 /v1/messages 结尾时应用渠道调参。比 kind 宽也比 kind 窄
	// (认 /x/v1/messages、不认 /v1/messages/),是收口前的既有判据,保留不改以免改变转发行为。
	anthropicTuning bool
}

func requestRelayPath(request *http.Request) relayPath {
	return relayManagedPath(request.URL.Path)
}

func relayManagedPath(urlPath string) relayPath {
	path := relayPath{client: relayRouteClient(urlPath), kind: pathOther}
	switch path.client {
	case serverconfig.ClientClaudeCode:
		path.rest = strings.TrimPrefix(urlPath, claudeRouteRoot)
		path.kind = claudePathKind(path.rest)
		path.anthropicTuning = strings.HasSuffix(path.rest, anthropicMessagesPath)
	case serverconfig.ClientCodex:
		path.rest = strings.TrimPrefix(urlPath, codexRouteRoot)
		path.shape = incomingOpenAIShape(path.rest)
		path.kind = codexPathKind(path.rest, path.shape)
	}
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
		return "/v1/responses"
	case strings.HasSuffix(trimmed, "/chat/completions"):
		return "/v1/chat/completions"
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
