// http_error.go 负责把非 2xx HTTP 响应整理成带响应体摘要的错误。
package modeladapter

import (
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	// maxErrorBodyBytes 表示错误响应体最多读取的字节数。
	maxErrorBodyBytes = 8192
)

// ProviderHTTPStatusError 是上游非 2xx 响应的错误。Error() 与改造前的 fmt.Errorf 文本
// 逐字节相同(status=/body= 抽取、local codex annotate、Cursor 端展示都依赖它);
// HTTPStatus() 供 reqdiag 按类型归类。刻意不实现 Unwrap,读体错误不参与 errors.Is 判定。
type ProviderHTTPStatusError struct {
	Prefix       string
	Status       int
	Body         string
	RetrySummary string
	ReadErr      error
}

// Error 返回与改造前相同的错误文本。
func (err *ProviderHTTPStatusError) Error() string {
	head := fmt.Sprintf("%s status=%d", err.Prefix, err.Status)
	if err.RetrySummary != "" {
		head += " " + err.RetrySummary
	}
	switch {
	case err.ReadErr != nil:
		return fmt.Sprintf("%s body_read_error=%v", head, err.ReadErr)
	case err.Body == "":
		return head
	default:
		return head + " body=" + err.Body
	}
}

// HTTPStatus 返回上游 HTTP 状态码。
func (err *ProviderHTTPStatusError) HTTPStatus() int { return err.Status }

// buildHTTPStatusError 读取响应体摘要并生成带状态码的错误。
func buildHTTPStatusError(prefix string, resp *http.Response) error {
	if resp == nil {
		return fmt.Errorf("%s response is nil", strings.TrimSpace(prefix))
	}
	limitedBody, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	statusErr := &ProviderHTTPStatusError{
		Prefix:       strings.TrimSpace(prefix),
		Status:       resp.StatusCode,
		RetrySummary: ProviderRetryAttemptSummary(resp),
	}
	if err != nil {
		statusErr.ReadErr = err
		return statusErr
	}
	statusErr.Body = strings.TrimSpace(string(limitedBody))
	return statusErr
}
