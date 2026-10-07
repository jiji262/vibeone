package relay

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
	"cursor/internal/reqdiag"
)

const (
	RelayUsageStageWebSocketUpstreamHandshake   RelayUsageStage = "websocket_upstream_handshake"
	RelayUsageStageWebSocketDownstreamHandshake RelayUsageStage = "websocket_downstream_handshake"
	RelayUsageStageWebSocketClientFrame         RelayUsageStage = "websocket_client_frame"
	RelayUsageStageWebSocketUpstreamFrame       RelayUsageStage = "websocket_upstream_frame"
)

type webSocketForwardOptions struct {
	upstreamURL string
	provider    serverconfig.ProviderConfig
	errorShape  errorShape
	applyAuth   func(*http.Request)
}

func isWebSocketUpgrade(request *http.Request) bool {
	return request != nil && strings.EqualFold(request.Header.Get("Upgrade"), "websocket") &&
		headerHasToken(request.Header, "Connection", "upgrade")
}

func (host *Host) handleClaudeWebSocket(writer http.ResponseWriter, request *http.Request) {
	tier := serverconfig.TierFromAlias(serverconfig.ClientClaudeCode, "")
	provider, target, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientClaudeCode, tier)
	if err != nil {
		writeSelfError(writer, anthropicErrorShape, selfError{class: reqdiag.ClassRouteMissing,
			status: http.StatusServiceUnavailable, detail: err.Error()})
		return
	}
	diagFromWriter(writer).noteRoute(tier, provider, target.ModelID)
	rest := strings.TrimPrefix(request.URL.Path, "/claude")
	options := webSocketForwardOptions{
		upstreamURL: claudeUpstreamURL(provider.BaseURL, rest, request.URL.RawQuery), provider: provider,
		errorShape: anthropicErrorShape,
		applyAuth: func(upstream *http.Request) {
			modeladapter.ApplyAnthropicCompatibleAuthHeaders(upstream, provider.APIKey)
		},
	}
	host.forwardWebSocket(writer, request, options)
}

func (host *Host) handleCodexWebSocket(writer http.ResponseWriter, request *http.Request) {
	tier := serverconfig.TierFromAlias(serverconfig.ClientCodex, "")
	provider, target, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientCodex, tier)
	if err != nil {
		writeSelfError(writer, openAIErrorShape, selfError{class: reqdiag.ClassRouteMissing,
			status: http.StatusServiceUnavailable, detail: err.Error()})
		return
	}
	diagFromWriter(writer).noteRoute(tier, provider, target.ModelID)
	rest, shape := strings.TrimPrefix(request.URL.Path, "/codex"), incomingOpenAIShape(strings.TrimPrefix(request.URL.Path, "/codex"))
	if shape != "" && target.OpenAIEndpoint != shape {
		writeSelfError(writer, openAIErrorShape, selfError{class: reqdiag.ClassRequestRejected,
			status: http.StatusServiceUnavailable, detail: "WebSocket 路径不支持端点形态转换"})
		return
	}
	options := webSocketForwardOptions{provider: provider, errorShape: openAIErrorShape}
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		if strings.TrimSpace(codexauth.Token()) == "" {
			writeSelfError(writer, openAIErrorShape, localCodexLoginMissing())
			return
		}
		options.upstreamURL = localCodexRelayURL(request.URL.Path, request.URL.RawQuery, shape)
		options.applyAuth = func(upstream *http.Request) { upstream.Header.Set("Authorization", "Bearer "+codexauth.Token()) }
	} else {
		options.upstreamURL = codexUpstreamURL(codexUpstreamRoute{
			baseURL: provider.BaseURL, endpoint: target.OpenAIEndpoint, rest: rest, rawQuery: request.URL.RawQuery, shape: shape})
		options.applyAuth = func(upstream *http.Request) { upstream.Header.Set("Authorization", "Bearer "+provider.APIKey) }
	}
	host.forwardWebSocket(writer, request, options)
}

func (host *Host) forwardWebSocket(writer http.ResponseWriter, request *http.Request, options webSocketForwardOptions) {
	modeladapter.MarkProviderActivity(options.provider.CredentialSource)
	upstream, err := http.NewRequestWithContext(request.Context(), request.Method, options.upstreamURL, nil)
	if err != nil {
		writeSelfError(writer, options.errorShape, selfError{class: reqdiag.ClassInternal,
			status: http.StatusInternalServerError, detail: "构造上游请求失败: " + err.Error()})
		return
	}
	copyWebSocketHeaders(upstream.Header, request.Header)
	options.applyAuth(upstream)
	applyCustomHeaders(upstream, options.provider)
	diagFromWriter(writer).noteUpstream(options.upstreamURL, upstream.Header, options.provider)
	upstream.Header.Set("Connection", "Upgrade")
	upstream.Header.Set("Upgrade", "websocket")
	identity := identityFromContext(request.Context())
	host.observeAuthenticatedRequest(upstream, nil, identity)
	response, err := host.upstream.Do(upstream)
	if err != nil {
		writeSelfError(writer, options.errorShape, upstreamRequestFailure(err, nil, request))
		return
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		host.forwardWebSocketError(writer, response, identity)
		return
	}
	host.proxyWebSocket(writer, response, identity)
}

func (host *Host) forwardWebSocketError(writer http.ResponseWriter, response *http.Response, identity relayRequestIdentity) {
	defer response.Body.Close()
	response.Body = captureUpstreamBody(response, host.usageObserver.Load(), identity)
	copyResponseHeaders(writer.Header(), response.Header)
	writer.WriteHeader(response.StatusCode)
	_, _ = io.Copy(writer, response.Body)
}

func (host *Host) proxyWebSocket(writer http.ResponseWriter, response *http.Response, identity relayRequestIdentity) {
	upstream, ok := response.Body.(io.ReadWriteCloser)
	if !ok {
		response.Body.Close()
		writeSelfError(writer, openAIErrorShape, selfError{class: reqdiag.ClassInternal,
			status: http.StatusBadGateway, detail: "上游 WebSocket 不支持双向流"})
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		upstream.Close()
		writeSelfError(writer, openAIErrorShape, selfError{class: reqdiag.ClassInternal,
			status: http.StatusInternalServerError, detail: "下游连接不支持 WebSocket"})
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if err := writeUpgradeResponse(buffered.Writer, response); err != nil {
		client.Close()
		upstream.Close()
		return
	}
	observer := host.usageObserver.Load()
	observeWebSocketHandshake(observer, response, identity)
	proxyWebSocketFrames(webSocketProxy{client: client, clientReader: buffered.Reader,
		upstream: upstream, observer: observer, identity: identity})
}

func writeUpgradeResponse(writer *bufio.Writer, response *http.Response) error {
	if _, err := fmt.Fprintf(writer, "HTTP/1.1 %d %s\r\n", response.StatusCode, http.StatusText(response.StatusCode)); err != nil {
		return err
	}
	if err := response.Header.Write(writer); err != nil {
		return err
	}
	if _, err := writer.WriteString("\r\n"); err != nil {
		return err
	}
	return writer.Flush()
}

func observeWebSocketHandshake(observer *UsageObserver, response *http.Response, identity relayRequestIdentity) {
	if observer == nil {
		return
	}
	observation := observationForResponse(response, nil, identity)
	observer.ObserveUpstreamResponseEntity(observation)
	observer.submit(RelayUsageStageWebSocketUpstreamHandshake, observation)
	observer.ObserveDownstreamResponseEntity(observation)
	observer.submit(RelayUsageStageWebSocketDownstreamHandshake, observation)
}

func copyWebSocketHeaders(destination, source http.Header) {
	for key, values := range source {
		for _, value := range values {
			destination.Add(key, value)
		}
	}
	for _, key := range strippedAuthHeaders {
		destination.Del(key)
	}
	for _, key := range hopByHopHeaders {
		if !strings.EqualFold(key, "Connection") && !strings.EqualFold(key, "Upgrade") {
			destination.Del(key)
		}
	}
	destination.Del(cookieHeader)
	destination.Del("Host")
	destination.Del("Content-Length")
}

func headerHasToken(header http.Header, name, token string) bool {
	for _, value := range header.Values(name) {
		for _, candidate := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(candidate), token) {
				return true
			}
		}
	}
	return false
}
