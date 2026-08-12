package otel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

var (
	ErrFanoutAppenderUnavailable = errors.New("fanout appender unavailable")
	ErrFanoutEnqueue             = errors.New("fanout enqueue failed")
	ErrFanoutTransportMismatch   = errors.New("fanout transport does not match inbound OTLP transport")
)

// FanoutAppender is the durable outbox boundary. Append must be idempotent by FanoutID.
type FanoutAppender interface {
	Append(context.Context, realtime.FanoutRecord) error
}

// FanoutPlannerOptions identifies the local receiver values that must never be replayed.
type FanoutPlannerOptions struct {
	SnapshotID        ExporterSnapshotID
	LocalToken        string
	LocalTokens       []string
	LocalTokenHeaders []string
	LocalEndpoints    []string
}

// FanoutPlanner converts a durably captured OTLP request into one durable outbox record.
// Capture and outbox fsyncs are intentionally separate: a crash between them is capture-only.
type FanoutPlanner struct {
	snapshot       OriginalExporterSnapshot
	snapshotID     ExporterSnapshotID
	appender       FanoutAppender
	localTokens    []string
	tokenHeaders   []string
	localEndpoints map[string]struct{}
	encodeSlots    chan struct{}
}

func NewFanoutPlanner(snapshot OriginalExporterSnapshot, appender FanoutAppender, options FanoutPlannerOptions) *FanoutPlanner {
	planner := &FanoutPlanner{
		snapshot: snapshot, appender: appender,
		localTokens:    append([]string(nil), options.LocalTokens...),
		tokenHeaders:   append([]string(nil), options.LocalTokenHeaders...),
		localEndpoints: make(map[string]struct{}, len(options.LocalEndpoints)),
		encodeSlots:    make(chan struct{}, fanoutEncodeConcurrency),
	}
	if options.LocalToken != "" {
		planner.localTokens = append(planner.localTokens, options.LocalToken)
	}
	if len(planner.tokenHeaders) == 0 {
		planner.tokenHeaders = []string{DefaultTokenHeader, fanoutLegacyTokenHeader}
	}
	for _, endpoint := range options.LocalEndpoints {
		if canonical := canonicalFanoutEndpoint(endpoint); canonical != "" {
			planner.localEndpoints[canonical] = struct{}{}
		}
	}
	planner.snapshotID = options.SnapshotID
	if planner.snapshotID == "" {
		planner.snapshotID, _ = NewExporterSnapshotID()
	}
	return planner
}

func (planner *FanoutPlanner) baseRecord(
	signal Signal,
	envelope realtime.CaptureEnvelope,
	source overlay.Source,
	destination Destination,
	headers http.Header,
	metadata map[string][]string,
) (realtime.FanoutRecord, error) {
	if strings.TrimSpace(envelope.EnvelopeID) == "" {
		return realtime.FanoutRecord{}, errors.New("fanout requires durable envelope identity")
	}
	destinationID := stableDestinationID(source, destination, headers, metadata)
	return realtime.FanoutRecord{
		FanoutID: stableFanoutID(envelope, signal), Signal: string(signal),
		DestinationID: destinationID, Endpoint: destination.endpoint, Protocol: destination.protocol,
		TLS: cloneTLS(destination.tls),
	}, nil
}

func (planner *FanoutPlanner) append(ctx context.Context, record realtime.FanoutRecord) error {
	if planner.appender == nil {
		return ErrFanoutAppenderUnavailable
	}
	if err := planner.appender.Append(ctx, record); err != nil {
		return ErrFanoutEnqueue
	}
	return nil
}

func (planner *FanoutPlanner) safeHeaders(source http.Header) http.Header {
	result := cloneHeader(source)
	if result == nil {
		result = make(http.Header)
	}
	stripUnsafeHTTPHeaders(result)
	planner.stripLocalValues(result)
	setFanoutHeader(result, FanoutHopHeader, "1")
	return result
}

func (planner *FanoutPlanner) safeMetadata(source map[string][]string) map[string][]string {
	result := map[string][]string(cloneMetadata(source))
	if result == nil {
		result = make(map[string][]string)
	}
	for _, name := range []string{"content-type", "grpc-encoding", "grpc-accept-encoding", "te", "user-agent"} {
		delete(result, name)
	}
	planner.stripLocalValues(result)
	result[strings.ToLower(FanoutHopHeader)] = []string{"1"}
	return result
}

func (planner *FanoutPlanner) stripLocalValues(values map[string][]string) {
	for key, entries := range values {
		if planner.isTokenHeader(key) {
			delete(values, key)
			continue
		}
		filtered := entries[:0]
		for _, entry := range entries {
			if !planner.isLocalToken(entry) {
				filtered = append(filtered, entry)
			}
		}
		if len(filtered) == 0 {
			delete(values, key)
		} else {
			values[key] = filtered
		}
	}
}

func (planner *FanoutPlanner) isTokenHeader(key string) bool {
	for _, name := range planner.tokenHeaders {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

func (planner *FanoutPlanner) isLocalToken(value string) bool {
	trimmed := strings.TrimSpace(value)
	for _, token := range planner.localTokens {
		if token != "" && (trimmed == token || strings.EqualFold(trimmed, "Bearer "+token)) {
			return true
		}
	}
	return false
}

func stripUnsafeHTTPHeaders(headers http.Header) {
	for _, name := range []string{"Connection", "Content-Encoding", "Content-Length", "Content-Type", "Keep-Alive", "Proxy-Connection", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		for key := range headers {
			if strings.EqualFold(key, name) {
				delete(headers, key)
			}
		}
	}
}

type destinationIdentity struct {
	Source                                         string
	Protocol, Endpoint, GRPCMethod, GRPCCompressor string
	ContentType, ContentEncoding                   string
	Headers, Metadata                              []identityValues
	TLS                                            realtime.TLSSnapshot
}

type identityValues struct {
	Name   string
	Values []string
}

func stableDestinationID(source overlay.Source, destination Destination, headers http.Header, metadata map[string][]string) string {
	payload, _ := json.Marshal(destinationIdentity{
		Source: string(source), Protocol: destination.protocol, Endpoint: destination.endpoint,
		GRPCMethod: destination.grpcMethod, GRPCCompressor: destination.grpcCompressor,
		ContentType: destination.contentType, ContentEncoding: destination.contentEncoding,
		Headers: canonicalValues(headers), Metadata: canonicalValues(metadata),
		TLS: cloneTLS(destination.tls),
	})
	return "destination-" + digestHex(payload)
}

func stableFanoutID(envelope realtime.CaptureEnvelope, signal Signal) string {
	identity := envelope.ProducerID + "\x00" + strconv.FormatUint(envelope.Sequence, 10) + "\x00" + envelope.EnvelopeID
	return "fanout-v1-" + digestHex([]byte(identity+"\x00"+string(signal)))
}

func digestHex(payload []byte) string {
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func canonicalValues(source map[string][]string) []identityValues {
	result := make([]identityValues, 0, len(source))
	for key, values := range source {
		result = append(result, identityValues{Name: strings.ToLower(key), Values: append([]string(nil), values...)})
	}
	sort.Slice(result, func(left, right int) bool { return result[left].Name < result[right].Name })
	return result
}

func firstNonEmpty(first, second string) string {
	if first != "" {
		return first
	}
	return second
}
