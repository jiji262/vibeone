// Package otel receives local OTLP telemetry over HTTP and h2c gRPC.
package otel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

// Receiver serves all OTLP transports through one HTTP server and listener.
type Receiver struct {
	config        Config
	sink          realtime.DurableSink
	server        *http.Server
	grpcServer    *grpc.Server
	listenerCount atomic.Int32
	rpcMu         sync.Mutex
	rpcStopping   bool
	activeRPC     sync.WaitGroup
	fanoutCtx     context.Context
	fanoutCancel  context.CancelFunc
}

// NewReceiver builds the shared HTTP/1 and h2c gRPC handler.
func NewReceiver(config Config, sink realtime.DurableSink) (*Receiver, error) {
	if (config.Token == "" && len(config.SourceTokens) == 0) || config.Sequencer == nil || sink == nil {
		return nil, fmt.Errorf("OTLP receiver requires token, sequencer, and durable sink")
	}
	sourceTokens, err := validateAndCloneSourceTokens(config.Token, config.SourceTokens)
	if err != nil {
		return nil, err
	}
	config.SourceTokens = sourceTokens
	if config.Fanout != nil {
		if err := config.Fanout.validateSourceTokens(config.SourceTokens); err != nil {
			return nil, err
		}
	}
	if config.Sequencer.ProducerID() == "" {
		return nil, fmt.Errorf("OTLP receiver requires producer identity")
	}
	if config.TokenHeader == "" {
		config.TokenHeader = DefaultTokenHeader
	}
	if config.Fanout != nil && config.Diagnostics == nil {
		return nil, fmt.Errorf("OTLP fanout requires persistent diagnostic sink")
	}
	config.FanoutEnqueueTimeout = boundedTimeout(config.FanoutEnqueueTimeout,
		defaultFanoutEnqueueTimeout, maximumFanoutEnqueueTimeout)
	config.DiagnosticTimeout = boundedTimeout(config.DiagnosticTimeout,
		defaultFanoutDiagnosticTimeout, maximumFanoutDiagnosticTimeout)
	fanoutCtx, fanoutCancel := context.WithCancel(context.Background())
	receiver := &Receiver{config: config, sink: sink, fanoutCtx: fanoutCtx, fanoutCancel: fanoutCancel}
	receiver.grpcServer = receiver.newGRPCServer()
	receiver.server = &http.Server{Handler: protocolMux(receiver.trackGRPC(receiver.grpcServer), receiver.httpHandler())}
	return receiver, nil
}

// Serve uses exactly the caller-provided listener for both protocols.
func (receiver *Receiver) Serve(listener net.Listener) error {
	if listener == nil {
		return fmt.Errorf("OTLP receiver requires listener")
	}
	if !receiver.listenerCount.CompareAndSwap(0, 1) {
		return fmt.Errorf("OTLP receiver already served")
	}
	return receiver.server.Serve(listener)
}

// ListenerCount reports whether the single listener has been consumed.
func (receiver *Receiver) ListenerCount() int {
	return int(receiver.listenerCount.Load())
}

// Shutdown drains HTTP and h2c requests before stopping the gRPC handler.
func (receiver *Receiver) Shutdown(ctx context.Context) error {
	defer receiver.fanoutCancel()
	receiver.rpcMu.Lock()
	receiver.rpcStopping = true
	receiver.rpcMu.Unlock()
	rpcDone := make(chan struct{})
	go func() {
		receiver.activeRPC.Wait()
		close(rpcDone)
	}()
	httpDone := make(chan error, 1)
	go func() { httpDone <- receiver.server.Shutdown(ctx) }()
	ctxDone := ctx.Done()
	var httpErr, timeoutErr error
	for rpcDone != nil || httpDone != nil {
		select {
		case <-rpcDone:
			rpcDone = nil
		case httpErr = <-httpDone:
			httpDone = nil
		case <-ctxDone:
			timeoutErr = ctx.Err()
			receiver.grpcServer.Stop()
			_ = receiver.server.Close()
			ctxDone = nil
		}
	}
	if timeoutErr == nil {
		receiver.grpcServer.Stop()
	}
	return errors.Join(httpErr, timeoutErr)
}

type rpcAdmittedKey struct{}

func (receiver *Receiver) trackGRPC(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !receiver.beginRPC() {
			handler.ServeHTTP(writer, request)
			return
		}
		defer receiver.activeRPC.Done()
		ctx := context.WithValue(request.Context(), rpcAdmittedKey{}, true)
		handler.ServeHTTP(writer, request.WithContext(ctx))
	})
}

func (receiver *Receiver) beginRPC() bool {
	receiver.rpcMu.Lock()
	defer receiver.rpcMu.Unlock()
	if receiver.rpcStopping {
		return false
	}
	receiver.activeRPC.Add(1)
	return true
}

func (receiver *Receiver) rejectsRPC(ctx context.Context) bool {
	if admitted, _ := ctx.Value(rpcAdmittedKey{}).(bool); admitted {
		return false
	}
	receiver.rpcMu.Lock()
	defer receiver.rpcMu.Unlock()
	return receiver.rpcStopping
}

func (receiver *Receiver) submit(ctx context.Context, signal Signal, records []semanticRecord, artifact artifact) (realtime.CaptureEnvelope, error) {
	stripReservedFanoutAttributes(records)
	var source overlay.Source
	var sourceState string
	if receiver.config.Fanout != nil {
		source, sourceState = receiver.config.Fanout.classifySource(records, authenticatedSource(ctx))
	}
	record, semantic := captureRecords(records, artifact.defaultKind, time.Now().UTC())
	if receiver.config.Fanout != nil {
		annotateSource(record.attributes, source, sourceState)
		record.attributes[FanoutSnapshotAttribute] = receiver.config.Fanout.SnapshotID()
	}
	record.attributes[FanoutSignalAttribute] = string(signal)
	sequence := receiver.config.Sequencer.NextSequence()
	if sequence == 0 {
		return realtime.CaptureEnvelope{}, fmt.Errorf("OTLP producer sequence lease exhausted")
	}
	envelope := realtime.CaptureEnvelope{
		EnvelopeID: realtime.NewEnvelopeID(), ProducerID: receiver.config.Sequencer.ProducerID(), Sequence: sequence,
		Source: "otel", Kind: record.Kind, SessionID: record.sessionID, RequestID: record.requestID,
		AttemptID: record.attemptID, OccurredAt: record.occurredAt.UTC(), Attributes: record.attributes,
		Headers: artifact.headers.Clone(), Payload: append([]byte(nil), artifact.payload...),
		ContentType: artifact.contentType, ContentEncoding: artifact.contentEncoding, Records: semantic,
	}
	if artifact.reencoded {
		envelope.Attributes[fanoutReencodedAttribute] = "true"
	}
	if err := receiver.sink.SubmitDurable(ctx, envelope); err != nil {
		return realtime.CaptureEnvelope{}, err
	}
	return envelope, nil
}

func (receiver *Receiver) enqueueHTTP(_ context.Context, signal Signal, envelope realtime.CaptureEnvelope, message ...proto.Message) {
	if receiver.config.Fanout == nil {
		return
	}
	operationCtx, cancel := context.WithTimeout(receiver.fanoutCtx, receiver.config.FanoutEnqueueTimeout)
	defer cancel()
	record, err := receiver.config.Fanout.AppendHTTP(operationCtx, signal, envelope, message...)
	receiver.recordFanoutFailure(signal, "http", SourceFromAttributes(envelope.Attributes), record, err)
}

func (receiver *Receiver) enqueueGRPC(_ context.Context, signal Signal, envelope realtime.CaptureEnvelope, message proto.Message) {
	if receiver.config.Fanout == nil {
		return
	}
	operationCtx, cancel := context.WithTimeout(receiver.fanoutCtx, receiver.config.FanoutEnqueueTimeout)
	defer cancel()
	record, err := receiver.config.Fanout.AppendGRPC(operationCtx, signal, envelope, message)
	receiver.recordFanoutFailure(signal, "grpc", SourceFromAttributes(envelope.Attributes), record, err)
}

func (receiver *Receiver) recordFanoutFailure(
	signal Signal,
	protocol string,
	source string,
	record realtime.FanoutRecord,
	err error,
) {
	if err == nil || receiver.config.Diagnostics == nil {
		return
	}
	event := FanoutDiagnostic{
		Code: FanoutEnqueueFailedAfterCapture, FanoutID: record.FanoutID,
		DestinationID: record.DestinationID, Source: validatedDiagnosticSource(source),
		Signal: string(signal), Protocol: protocol,
		OccurredAt: time.Now().UTC(),
	}
	event.Code = fanoutDiagnosticCode(err)
	diagnosticCtx, cancel := context.WithTimeout(receiver.fanoutCtx, receiver.config.DiagnosticTimeout)
	defer cancel()
	_ = receiver.config.Diagnostics.RecordFanoutDiagnostic(diagnosticCtx, event)
}

func validatedDiagnosticSource(value string) string {
	source := overlay.Source(value)
	if source == overlay.Claude || source == overlay.Codex {
		return string(source)
	}
	return ""
}

func boundedTimeout(value, fallback, maximum time.Duration) time.Duration {
	if value <= 0 || value > maximum {
		return fallback
	}
	return value
}

func fanoutDiagnosticCode(err error) string {
	if errors.Is(err, ErrFanoutSourceAmbiguous) {
		return FanoutSourceAmbiguousAfterCapture
	}
	if errors.Is(err, ErrFanoutSourceUnknown) {
		return FanoutSourceUnknownAfterCapture
	}
	return FanoutEnqueueFailedAfterCapture
}

type artifact struct {
	payload                      []byte
	contentType, contentEncoding string
	headers                      http.Header
	reencoded                    bool
	defaultKind                  string
}

func cloneAttributes(source map[string]string) map[string]string {
	result := make(map[string]string, len(source)+1)
	for key, value := range source {
		result[key] = value
	}
	return result
}

func captureRecords(records []semanticRecord, defaultKind string, fallback time.Time) (semanticRecord, []realtime.SemanticRecord) {
	if len(records) == 0 {
		return semanticRecord{Kind: defaultKind, occurredAt: fallback, attributes: map[string]string{}}, nil
	}
	semantic := make([]realtime.SemanticRecord, len(records))
	for index, record := range records {
		if record.occurredAt.IsZero() {
			record.occurredAt = fallback
		}
		semantic[index] = realtime.SemanticRecord{
			Kind: record.Kind, SessionID: record.sessionID, RequestID: record.requestID,
			AttemptID: record.attemptID, OccurredAt: record.occurredAt.UTC(), Attributes: cloneAttributes(record.attributes),
		}
	}
	primary := records[0]
	primary.occurredAt = semantic[0].OccurredAt
	primary.attributes = cloneAttributes(primary.attributes)
	return primary, semantic
}

func (receiver *Receiver) evidenceHeaders(header http.Header) http.Header {
	result := header.Clone()
	result.Del("Authorization")
	// 认证接受哪个头名,证据里就必须剥掉哪个——漏剥等于把凭据落盘。
	result.Del(receiver.config.TokenHeader)
	return result
}
