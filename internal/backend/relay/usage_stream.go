package relay

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

const (
	maxProviderUsageBytes   = 1 << 20
	maxSSEFrameCaptureBytes = 64 << 10
	// RelayUsageSSEFrameCaptureLimitExceededReason identifies dropped oversized SSE evidence.
	RelayUsageSSEFrameCaptureLimitExceededReason = "sse_frame_capture_limit_exceeded"
)

const (
	RelayUsageStageUpstreamSSEFrame   RelayUsageStage = "upstream_sse_frame"
	RelayUsageStageDownstreamSSEFrame RelayUsageStage = "downstream_sse_frame"
	RelayUsageStageProviderUsage      RelayUsageStage = "provider_usage"
)

type sseFramer struct {
	observer *UsageObserver
	identity relayRequestIdentity
	stage    RelayUsageStage
	buffer   []byte
	scanAt   int
	disabled bool
}

func newSSEFramer(observer *UsageObserver, identity relayRequestIdentity, stage RelayUsageStage) *sseFramer {
	return &sseFramer{observer: observer, identity: identity, stage: stage}
}

func (framer *sseFramer) Write(chunk []byte) {
	for len(chunk) != 0 && !framer.disabled {
		room := maxSSEFrameCaptureBytes - len(framer.buffer)
		if room == 0 {
			framer.stopCapture()
			return
		}
		count := min(len(chunk), room)
		framer.buffer = append(framer.buffer, chunk[:count]...)
		chunk = chunk[count:]
		framer.emitCompleteFrames()
		if len(framer.buffer) == maxSSEFrameCaptureBytes {
			framer.stopCapture()
		}
	}
}

func (framer *sseFramer) Finish() {
	if !framer.disabled && len(framer.buffer) != 0 {
		framer.emit(framer.buffer)
	}
	framer.buffer = nil
	framer.scanAt = 0
}

func (framer *sseFramer) emitCompleteFrames() {
	for {
		end := sseFrameEndFrom(framer.buffer, framer.scanAt)
		if end == 0 {
			framer.scanAt = max(0, len(framer.buffer)-3)
			return
		}
		framer.emit(framer.buffer[:end])
		framer.buffer = framer.buffer[end:]
		framer.scanAt = 0
	}
}

func (framer *sseFramer) stopCapture() {
	framer.disabled = true
	framer.buffer = nil
	framer.scanAt = 0
	framer.observer.recordSSEFrameCaptureLimitExceeded()
}

func (framer *sseFramer) emit(frame []byte) {
	observation := RelayUsageObservation{
		SessionID: framer.identity.sessionID, RequestID: framer.identity.requestID,
		AttemptID: framer.identity.attemptID, Body: frame, ContentType: "text/event-stream",
	}
	framer.observer.submit(framer.stage, observation)
	if payload := sseData(frame); len(payload) != 0 {
		framer.observer.observeProviderPayload(framer.identity, payload)
	}
}

func sseFrameEndFrom(buffer []byte, start int) int {
	for index := start; index < len(buffer); index++ {
		if index+1 < len(buffer) && buffer[index] == '\n' && buffer[index+1] == '\n' {
			return index + 2
		}
		if index+3 < len(buffer) && buffer[index] == '\r' && buffer[index+1] == '\n' &&
			buffer[index+2] == '\r' && buffer[index+3] == '\n' {
			return index + 4
		}
	}
	return 0
}

func sseData(frame []byte) []byte {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(frame), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "data:") {
			lines = append(lines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func (observer *UsageObserver) recordSSEFrameCaptureLimitExceeded() {
	if observer == nil || observer.queue == nil {
		return
	}
	occurredAt := time.Now().UTC()
	sequence, ok := observer.takeSequence()
	if !ok {
		observer.recordSequenceLeaseExhausted(occurredAt)
		return
	}
	observer.queue.RecordGap(realtime.SequenceGap{
		ProducerID: observer.producerID, SourceID: RelayUsageSource,
		SequenceStart: sequence, SequenceEnd: sequence,
		From: occurredAt, To: occurredAt,
		Reason: RelayUsageSSEFrameCaptureLimitExceededReason, Exact: true,
	})
}

func (observer *UsageObserver) observeProviderPayload(identity relayRequestIdentity, payload []byte) {
	providerUsage, err := parseProviderUsage(identity.provider, payload)
	if observer == nil || err != nil {
		return
	}
	sequence, ok := observer.takeSequence()
	if !ok {
		observer.recordSequenceLeaseExhausted(time.Now().UTC())
		return
	}
	observation := RelayUsageObservation{SessionID: identity.sessionID, RequestID: firstNonEmpty(providerUsage.RequestID, identity.requestID), AttemptID: identity.attemptID, Body: payload, ContentType: "application/json"}
	metadata := observer.buildEnvelopeMetadata(RelayUsageStageProviderUsage, sequence, time.Now().UTC(), observation)
	observer.queue.TrySubmitFactory(metadata, func() realtime.CaptureEnvelope {
		envelope := ownRelayUsageEvidence(metadata, observation)
		envelope.Records = []realtime.SemanticRecord{{Kind: string(RelayUsageStageProviderUsage), SessionID: identity.sessionID, RequestID: observation.RequestID, AttemptID: identity.attemptID, OccurredAt: envelope.OccurredAt, Attributes: providerUsageAttributes(providerUsage)}}
		return envelope
	})
}

func parseProviderUsage(provider string, payload []byte) (ProviderUsage, error) {
	if provider == "anthropic" {
		return ParseAnthropicUsage(payload)
	}
	return ParseOpenAIUsage(payload)
}

func providerUsageAttributes(value ProviderUsage) map[string]string {
	attributes := map[string]string{
		"provider": value.Provider, "model": value.Model, "status": value.Status,
		"billing_surface": value.BillingSurface, "region": value.Region, "tier": value.Tier,
	}
	addTokenAttributes(attributes, value.TokenUsage)
	return attributes
}

func addTokenAttributes(attributes map[string]string, tokens usage.TokenUsage) {
	values := map[string]*int64{
		"input_non_cached": tokens.InputNonCached, "input_cache_read": tokens.InputCacheRead,
		"input_cache_write": tokens.InputCacheWrite, "input_cache_write_5m": tokens.InputCacheWrite5m,
		"input_cache_write_1h": tokens.InputCacheWrite1h, "input_cache_write_unknown": tokens.InputCacheWriteUnknown,
		"output_non_reasoning": tokens.OutputNonReasoning, "output_reasoning": tokens.OutputReasoning,
	}
	for key, value := range values {
		if value != nil {
			attributes[key] = fmt.Sprintf("%d", *value)
		}
	}
}

func firstHeader(header http.Header, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(header.Get(name)); value != "" {
			return value
		}
	}
	return ""
}

func stringField(payload map[string]any, name string) string {
	value, _ := payload[name].(string)
	return value
}

func isEventStream(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/event-stream")
}
