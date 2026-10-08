package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/realtime"
)

type relayIdentityContextKey struct{}

type relayRequestIdentity struct {
	sessionID string
	requestID string
	attemptID string
	provider  string
}

type relayUsageRequest struct {
	request *http.Request
	writer  *usageResponseWriter
}

func (host *Host) beginUsage(writer http.ResponseWriter, request *http.Request, body []byte) relayUsageRequest {
	identity := identityFromRequest(request, body)
	diagFromWriter(writer).noteRequestID(identity.requestID)
	request = request.WithContext(context.WithValue(request.Context(), relayIdentityContextKey{}, identity))
	observer := host.usageObserver.Load()
	if observer != nil {
		observer.ObserveClientRequest(observationForRequest(request, body, identity))
	}
	return relayUsageRequest{request: request, writer: newUsageResponseWriter(writer, observer, identity)}
}

func (capture relayUsageRequest) Finish() { capture.writer.Finish() }

func identityFromRequest(request *http.Request, body []byte) relayRequestIdentity {
	identity := relayRequestIdentity{
		sessionID: firstHeader(request.Header, "Session-Id", "X-Session-Id", "Conversation-Id"),
		requestID: firstHeader(request.Header, "Request-Id", "X-Request-Id", "OpenAI-Request-Id"),
	}
	var payload map[string]any
	if len(body) != 0 && json.Unmarshal(body, &payload) == nil {
		identity.sessionID = firstNonEmpty(identity.sessionID, stringField(payload, "session_id"), stringField(payload, "conversation_id"))
		identity.requestID = firstNonEmpty(identity.requestID, stringField(payload, "request_id"))
	}
	if identity.requestID == "" {
		identity.requestID = realtime.NewEnvelopeID()
	}
	identity.attemptID = identity.requestID + ":attempt:1"
	if relayRouteClient(request.URL.Path) == serverconfig.ClientClaudeCode {
		identity.provider = "anthropic"
	} else {
		identity.provider = "openai"
	}
	return identity
}

func identityFromContext(ctx context.Context) relayRequestIdentity {
	identity, _ := ctx.Value(relayIdentityContextKey{}).(relayRequestIdentity)
	return identity
}

func observationForRequest(request *http.Request, body []byte, identity relayRequestIdentity) RelayUsageObservation {
	return RelayUsageObservation{
		SessionID: identity.sessionID, RequestID: identity.requestID, AttemptID: identity.attemptID,
		Headers: request.Header, Body: body, ContentType: request.Header.Get("Content-Type"),
		ContentEncoding: request.Header.Get("Content-Encoding"),
	}
}

func (host *Host) observeAuthenticatedRequest(request *http.Request, body []byte, identity relayRequestIdentity) {
	observer := host.usageObserver.Load()
	if observer != nil {
		observer.ObserveAuthenticatedUpstreamRequest(observationForRequest(request, body, identity))
	}
}

func observationForResponse(response *http.Response, body []byte, identity relayRequestIdentity) RelayUsageObservation {
	return RelayUsageObservation{
		SessionID: identity.sessionID, RequestID: identity.requestID, AttemptID: identity.attemptID,
		StatusCode: response.StatusCode, Headers: response.Header, Body: body,
		ContentType: response.Header.Get("Content-Type"), ContentEncoding: response.Header.Get("Content-Encoding"),
	}
}

type usageResponseWriter struct {
	http.ResponseWriter
	observer *UsageObserver
	identity relayRequestIdentity
	status   int
	framer   *sseFramer
}

func newUsageResponseWriter(writer http.ResponseWriter, observer *UsageObserver, identity relayRequestIdentity) *usageResponseWriter {
	return &usageResponseWriter{ResponseWriter: writer, observer: observer, identity: identity}
}

func (writer *usageResponseWriter) WriteHeader(status int) {
	if writer.status != 0 {
		return
	}
	writer.status = status
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *usageResponseWriter) Write(body []byte) (int, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	written, err := writer.ResponseWriter.Write(body)
	if written > 0 {
		writer.capture(body[:written])
	}
	return written, err
}

func (writer *usageResponseWriter) capture(body []byte) {
	if writer.observer == nil {
		return
	}
	observation := RelayUsageObservation{
		SessionID: writer.identity.sessionID, RequestID: writer.identity.requestID, AttemptID: writer.identity.attemptID,
		StatusCode: writer.status, Headers: writer.Header(), Body: body,
		ContentType: writer.Header().Get("Content-Type"), ContentEncoding: writer.Header().Get("Content-Encoding"),
	}
	writer.observer.ObserveDownstreamResponseEntity(observation)
	if isEventStream(observation.ContentType) && observation.ContentEncoding == "" {
		if writer.framer == nil {
			writer.framer = newSSEFramer(writer.observer, writer.identity, RelayUsageStageDownstreamSSEFrame)
		}
		writer.framer.Write(body)
	}
}

func (writer *usageResponseWriter) Finish() {
	if writer.framer != nil {
		writer.framer.Finish()
	}
}

func (writer *usageResponseWriter) Flush() {
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (writer *usageResponseWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

func (writer *usageResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := writer.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	return hijacker.Hijack()
}
