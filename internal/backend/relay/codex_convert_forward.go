package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
)

// forwardCodexConverted:客户端 responses 形态、渠道 chat 形态时的转换转发入口。
// payload 是已解析的客户端原始请求体(model 仍是别名)。
func (host *Host) forwardCodexConverted(w http.ResponseWriter, r *http.Request, provider serverconfig.ProviderConfig, target serverconfig.ProviderModelConfig, payload map[string]any) {
	converted, err := convertResponsesRequestToChat(payload)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "responses→chat 转换失败: "+err.Error())
		return
	}
	converted["model"] = target.ModelID
	applyOpenAIExtraParams(converted, target.OpenAIEndpoint, target)
	encoded, err := json.Marshal(converted)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+err.Error())
		return
	}
	upstreamURL := modeladapter.OpenAIEndpointURL(provider.BaseURL, target.OpenAIEndpoint)
	if r.URL.RawQuery != "" {
		upstreamURL += "?" + r.URL.RawQuery
	}
	host.forwardConverted(w, r, upstreamURL, encoded, provider, isTrue(converted["stream"]))
}

// forwardConverted 发出 chat 请求并把响应转回 responses 形态。
// 流式路径逐帧转译逐帧 Flush,绝不整体缓冲;空闲兜底复用 providerStreamIdleTimeout。
func (host *Host) forwardConverted(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, streaming bool) {
	// 即将真正转发给上游,登记渠道活跃度(见 agent/model/activity.go 键选型说明)。
	modeladapter.MarkProviderActivity(provider.CredentialSource)
	idleCtx, watchdog := modeladapter.NewProviderStreamIdleWatchdog(r.Context(), host.idleTimeout(r.Context()))
	defer watchdog.Stop()
	upstreamReq, err := http.NewRequestWithContext(idleCtx, r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyForwardHeaders(upstreamReq.Header, r.Header)
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+provider.APIKey)
	applyCustomHeaders(upstreamReq, provider)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		if idleErr := watchdog.Err(); idleErr != nil {
			err = idleErr
		}
		writeOpenAIError(w, http.StatusBadGateway, "请求上游失败: "+err.Error())
		return
	}
	watchdog.AttachBody(response.Body)
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		writeNormalizedOpenAIError(w, response)
		return
	}
	if streaming {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		transcodeChatStreamToResponses(w, response.Body, watchdog)
		return
	}
	writeConvertedChatResponse(w, response)
}

// transcodeChatStreamToResponses 逐行读上游 chat SSE,实时转译并写给客户端。
// [DONE] 哨兵不透传;上游中途断流补发 response.failed(r3 §3.4 / §4.3)。
func transcodeChatStreamToResponses(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog) {
	flusher, _ := w.(http.Flusher)
	transcoder := newChatToResponsesTranscoder(func(eventType string, payload map[string]any) error {
		return writeResponsesSSE(w, flusher, eventType, payload)
	}, watchdog.MarkEffectiveContent)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), maxRelayBodyBytes)
	sawDone := false
	for scanner.Scan() {
		// 只要从上游实际扫到一行(含 SSE 心跳注释行 `: ping`、空行),就视为有效
		// 内容并重置空闲计时,与直通转发路径 streamCopy「任意字节即有效」保持
		// 一致语义,避免长思考阶段仅靠心跳保活的上游被误判为死连接(finding #4)。
		watchdog.MarkEffectiveContent()
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			break
		}
		if data == "" {
			continue
		}
		if err := transcoder.feed([]byte(data)); err != nil {
			return
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		if idleErr := watchdog.Err(); idleErr != nil {
			scanErr = idleErr
		}
		transcoder.finish(scanErr)
		return
	}
	if !sawDone && transcoder.finishReason == "" {
		transcoder.finish(fmt.Errorf("上游流未正常收口即断开"))
		return
	}
	transcoder.finish(nil)
}

// writeResponsesSSE 写一帧 responses SSE(event+data 双行)并立即 Flush。
func writeResponsesSSE(w http.ResponseWriter, flusher http.Flusher, eventType string, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, encoded); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

// writeConvertedChatResponse 读取非流式 chat 响应并转成 responses JSON 返回。
func writeConvertedChatResponse(w http.ResponseWriter, response *http.Response) {
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRelayBodyBytes))
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "读取上游响应失败: "+err.Error())
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "上游响应不是合法 JSON: "+err.Error())
		return
	}
	writeJSONStatus(w, http.StatusOK, convertChatResponseToResponses(payload))
}

// writeNormalizedOpenAIError 把上游错误体规范化为标准 OpenAI 结构后原状态码返回。
// chat 与 responses 的错误体本就同构,规范化的意义是补齐缺失的 type/param/code
// 并显式测试这条"看似不用写"的路径(r3 §4.1)。
func writeNormalizedOpenAIError(w http.ResponseWriter, response *http.Response) {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxRelayBodyBytes))
	message := strings.TrimSpace(string(data))
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err == nil {
		if errObj, ok := payload["error"].(map[string]any); ok {
			if text, ok := errObj["message"].(string); ok && text != "" {
				message = text
			}
			writeJSONStatus(w, response.StatusCode, map[string]any{"error": map[string]any{
				"message": message,
				"type":    errorTypeOrDefault(errObj["type"], response.StatusCode),
				"param":   errObj["param"],
				"code":    errObj["code"],
			}})
			return
		}
	}
	writeJSONStatus(w, response.StatusCode, map[string]any{"error": map[string]any{
		"message": message, "type": openAIErrorTypeForStatus(response.StatusCode),
		"param": nil, "code": nil,
	}})
}

func errorTypeOrDefault(raw any, status int) string {
	if text, ok := raw.(string); ok && text != "" {
		return text
	}
	return openAIErrorTypeForStatus(status)
}

func writeJSONStatus(w http.ResponseWriter, status int, payload map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// openAIErrorTypeForStatus 按状态码映射标准错误 type(r3 §4.1 映射表)。
func openAIErrorTypeForStatus(status int) string {
	switch {
	case status == 401:
		return "authentication_error"
	case status == 403:
		return "permission_error"
	case status == 404:
		return "not_found_error"
	case status == 408 || status == 409 || status == 425 || status == 429:
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}
