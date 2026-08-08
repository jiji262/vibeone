package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	serverconfig "cursor/internal/backend/server/config"
)

// maxRelayBodyBytes 与 MITM 侧保持同级别的 64MB 请求体上限。
const maxRelayBodyBytes = 64 << 20

type errorWriterFunc func(http.ResponseWriter, int, string)

// hopByHopHeaders 逐跳头不转发;strippedAuthHeaders 剥离客户端占位鉴权。
var hopByHopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

var strippedAuthHeaders = []string{"Authorization", "X-Api-Key", "Api-Key"}

func readLimitedBody(r *http.Request) ([]byte, bool, error) {
	if r.Body == nil {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRelayBodyBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxRelayBodyBytes {
		return nil, true, nil
	}
	return data, false, nil
}

func copyForwardHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
	for _, key := range strippedAuthHeaders {
		dst.Del(key)
	}
	dst.Del("Host")
	dst.Del("Content-Length")
	// 交给 Go transport 自协商压缩,响应侧自动解压后透传,语义最稳。
	dst.Del("Accept-Encoding")
}

func copyResponseHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
}

// applyCustomHeaders 应用 Provider 级自定义请求头,最后执行以便覆盖默认值。
func applyCustomHeaders(req *http.Request, provider serverconfig.ProviderConfig) {
	if !provider.CustomHeadersEnabled {
		return
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(provider.CustomHeadersJSON), &headers); err != nil {
		return
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}

// forward 发起上游请求并流式回写:每读一块立即 Flush,SSE 零缓冲。
func (host *Host) forward(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, writeError errorWriterFunc, applyAuth func(*http.Request)) {
	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyForwardHeaders(upstreamReq.Header, r.Header)
	applyAuth(upstreamReq)
	applyCustomHeaders(upstreamReq, provider)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, "请求上游失败: "+err.Error())
		return
	}
	defer response.Body.Close()
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	streamCopy(w, response.Body)
}

func streamCopy(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}
