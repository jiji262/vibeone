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
	writeError  errorWriterFunc
	applyAuth   func(*http.Request)
}

func isWebSocketUpgrade(request *http.Request) bool {
	return request != nil && strings.EqualFold(request.Header.Get("Upgrade"), "websocket") &&
		headerHasToken(request.Header, "Connection", "upgrade")
}

func (host *Host) handleClaudeWebSocket(writer http.ResponseWriter, request *http.Request) {
	provider, _, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientClaudeCode,
		serverconfig.TierFromAlias(serverconfig.ClientClaudeCode, ""))
	if err != nil {
		writeAnthropicError(writer, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest := strings.TrimPrefix(request.URL.Path, "/claude")
	options := webSocketForwardOptions{
		upstreamURL: claudeUpstreamURL(provider.BaseURL, rest, request.URL.RawQuery), provider: provider,
		writeError: writeAnthropicError,
		applyAuth: func(upstream *http.Request) {
			modeladapter.ApplyAnthropicCompatibleAuthHeaders(upstream, provider.APIKey)
		},
	}
	host.forwardWebSocket(writer, request, options)
}

func (host *Host) handleCodexWebSocket(writer http.ResponseWriter, request *http.Request) {
	provider, target, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientCodex,
		serverconfig.TierFromAlias(serverconfig.ClientCodex, ""))
	if err != nil {
		writeOpenAIError(writer, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest, shape := strings.TrimPrefix(request.URL.Path, "/codex"), incomingOpenAIShape(strings.TrimPrefix(request.URL.Path, "/codex"))
	if shape != "" && target.OpenAIEndpoint != shape {
		writeOpenAIError(writer, http.StatusServiceUnavailable, "WebSocket 路径不支持端点形态转换")
		return
	}
	options := webSocketForwardOptions{provider: provider, writeError: writeOpenAIError}
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		if strings.TrimSpace(codexauth.Token()) == "" {
			writeOpenAIError(writer, http.StatusServiceUnavailable, "本机 Codex 登录态不可用，请先运行 codex login")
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
		options.writeError(writer, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyWebSocketHeaders(upstream.Header, request.Header)
	options.applyAuth(upstream)
	applyCustomHeaders(upstream, options.provider)
	upstream.Header.Set("Connection", "Upgrade")
	upstream.Header.Set("Upgrade", "websocket")
	identity := identityFromContext(request.Context())
	host.observeAuthenticatedRequest(upstream, nil, identity)
	response, err := host.upstream.Do(upstream)
	if err != nil {
		options.writeError(writer, http.StatusBadGateway, "请求上游失败: "+err.Error())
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
		writeOpenAIError(writer, http.StatusBadGateway, "上游 WebSocket 不支持双向流")
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		upstream.Close()
		writeOpenAIError(writer, http.StatusInternalServerError, "下游连接不支持 WebSocket")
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
