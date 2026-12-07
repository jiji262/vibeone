// reasoning_metadata.go 保存 history/replay 共用的 reasoning metadata 判定。
package forwarder

import (
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
)

func hasReplayableReasoningPayload(reasoningContent string, reasoningSignature string, reasoningSignatureSource string) bool {
	return strings.TrimSpace(reasoningContent) != "" || isEncryptedResponsesReasoning(reasoningSignature, reasoningSignatureSource)
}

// hasStandaloneReasoning 判断工具调用已全部剔除、也没有正文的消息，剩下的推理还能不能单独回放。
// Responses 加密推理不能：上游要求 reasoning 项后面紧跟它产生的调用或正文。只看这条消息自己，不看前后：
// 后面一追加新条目结论就变的话，已经发出去的前缀也会跟着变。
func hasStandaloneReasoning(reasoningContent string, reasoningSignature string, reasoningSignatureSource string) bool {
	return strings.TrimSpace(reasoningContent) != "" && !isEncryptedResponsesReasoning(reasoningSignature, reasoningSignatureSource)
}

func isEncryptedResponsesReasoning(reasoningSignature string, reasoningSignatureSource string) bool {
	return strings.TrimSpace(reasoningSignature) != "" &&
		strings.TrimSpace(reasoningSignatureSource) == modeladapter.ReasoningSignatureSourceOpenAIResponses
}
