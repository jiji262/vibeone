package relay

import (
	"bytes"
	"context"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

type firstByteRecorder struct {
	*httptest.ResponseRecorder
	firstWrite time.Time
	startedAt  time.Time
}

func (recorder *firstByteRecorder) WriteHeader(statusCode int) {
	if recorder.firstWrite.IsZero() {
		recorder.firstWrite = time.Now()
	}
	recorder.ResponseRecorder.WriteHeader(statusCode)
}

func TestRelayCapturesFourStages(t *testing.T) {
	queue := realtime.NewRelayQueue(4)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{
		ProducerID: "producer-1", Start: 41, End: 44,
	})
	observation := RelayUsageObservation{
		SessionID: "session-1", RequestID: "request-1", AttemptID: "attempt-1",
		StatusCode: http.StatusMultiStatus, Headers: http.Header{"X-Test": {"a", "b"}},
		Body: []byte("entity"), ContentType: "application/json", ContentEncoding: "gzip",
	}
	startedAt := time.Now().UTC()
	observer.ObserveClientRequest(observation)
	observer.ObserveAuthenticatedUpstreamRequest(observation)
	observer.ObserveUpstreamResponseEntity(observation)
	observer.ObserveDownstreamResponseEntity(observation)
	finishedAt := time.Now().UTC()

	events := receiveEnvelopes(t, queue, 4)
	assertRelayStages(t, events, observation, startedAt, finishedAt)
}

func mustUsageObserver(t *testing.T, queue *realtime.RelayQueue, lease UsageSequenceLease) *UsageObserver {
	t.Helper()
	observer, err := NewUsageObserver(queue, lease)
	if err != nil {
		t.Fatal(err)
	}
	return observer
}

func receiveEnvelopes(t *testing.T, queue *realtime.RelayQueue, count int) []realtime.CaptureEnvelope {
	t.Helper()
	events := make([]realtime.CaptureEnvelope, 0, count)
	for range count {
		event, err := queue.Receive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

func assertRelayStages(t *testing.T, events []realtime.CaptureEnvelope, want RelayUsageObservation, startedAt, finishedAt time.Time) {
	t.Helper()
	wantStages := []RelayUsageStage{
		RelayUsageStageClientRequest,
		RelayUsageStageAuthenticatedUpstreamRequest,
		RelayUsageStageUpstreamResponseEntity,
		RelayUsageStageDownstreamResponseEntity,
	}
	if len(events) != len(wantStages) {
		t.Fatalf("events = %d, want %d", len(events), len(wantStages))
	}
	for index, event := range events {
		if event.Kind != string(wantStages[index]) || event.Sequence != uint64(41+index) {
			t.Fatalf("event[%d] kind/sequence = %q/%d", index, event.Kind, event.Sequence)
		}
		assertRelayEnvelope(t, event, want, startedAt, finishedAt)
	}
}

func assertRelayEnvelope(t *testing.T, event realtime.CaptureEnvelope, want RelayUsageObservation, startedAt, finishedAt time.Time) {
	t.Helper()
	if event.Source != RelayUsageSource || event.ProducerID != "producer-1" {
		t.Fatalf("source/producer = %q/%q", event.Source, event.ProducerID)
	}
	if event.EnvelopeID == "" || event.SessionID != want.SessionID || event.RequestID != want.RequestID || event.AttemptID != want.AttemptID {
		t.Fatalf("identity fields not preserved: %#v", event)
	}
	if event.OccurredAt.Before(startedAt) || event.OccurredAt.After(finishedAt) || event.OccurredAt.Location() != time.UTC {
		t.Fatalf("occurredAt = %v, want UTC within [%v,%v]", event.OccurredAt, startedAt, finishedAt)
	}
	if event.Attributes[RelayUsageStatusCodeAttribute] != "207" || event.Headers.Get("X-Test") != "a" {
		t.Fatalf("status/headers not preserved: %#v / %#v", event.Attributes, event.Headers)
	}
	if !bytes.Equal(event.Payload, want.Body) || event.ContentType != want.ContentType || event.ContentEncoding != want.ContentEncoding {
		t.Fatalf("entity fields not preserved: %#v", event)
	}
}

func TestRelayUsageObserverDeepCopiesMutableValues(t *testing.T) {
	queue := realtime.NewRelayQueue(1)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "producer-copy", Start: 1, End: 1})
	headers := http.Header{"X-Value": {"before", "second"}}
	body := []byte("before")
	observer.ObserveClientRequest(RelayUsageObservation{Headers: headers, Body: body})
	headers["X-Value"][0], body[0] = "after", 'X'
	headers.Set("X-New", "after")

	event := receiveEnvelopes(t, queue, 1)[0]
	if event.Headers.Get("X-Value") != "before" || event.Headers.Get("X-New") != "" {
		t.Fatalf("submitted headers alias caller values: %#v", event.Headers)
	}
	if string(event.Payload) != "before" {
		t.Fatalf("submitted payload aliases caller bytes: %q", event.Payload)
	}
}

func TestRelayUsageObserverSuccessfulCaptureCopiesBodyOnce(t *testing.T) {
	queue := realtime.NewRelayQueue(1)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "producer-once", Start: 1, End: 1})
	body := make([]byte, 16<<20)
	allocated := allocatedBy(func() {
		observer.ObserveUpstreamResponseEntity(RelayUsageObservation{Body: body})
	})
	if limit := uint64(len(body) * 3 / 2); allocated > limit {
		t.Fatalf("successful capture allocated %d bytes, want one body copy <= %d", allocated, limit)
	}
	event := receiveEnvelopes(t, queue, 1)[0]
	if len(event.Payload) != len(body) {
		t.Fatalf("captured body bytes = %d, want %d", len(event.Payload), len(body))
	}
}

func TestSaturatedQueueSkips64MiBCloneAndPreservesResponse(t *testing.T) {
	baseline := serveObservedResponse(t, &UsageObserver{}, nil)
	queue := realtime.NewRelayQueue(1)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "producer-full", Start: 1, End: 2})
	observer.ObserveClientRequest(RelayUsageObservation{})
	body := make([]byte, 64<<20)
	var saturated *firstByteRecorder
	allocated := allocatedBy(func() {
		saturated = serveObservedResponse(t, observer, body)
	})

	if saturated.Code != baseline.Code || saturated.Body.String() != baseline.Body.String() {
		t.Fatalf("saturated capture changed data path: baseline=%d/%q saturated=%d/%q",
			baseline.Code, baseline.Body.String(), saturated.Code, saturated.Body.String())
	}
	if delay := saturated.firstWrite.Sub(saturated.startedAt); delay >= time.Millisecond {
		t.Fatalf("saturated observer first byte took %s, want <1ms", delay)
	}
	if allocated >= 1<<20 {
		t.Fatalf("saturated observer allocated %d bytes, want <1MiB metadata only", allocated)
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 2 || gaps[0].SequenceEnd != 2 {
		t.Fatalf("queue gaps = %#v, want exact rejected sequence 2", gaps)
	}
}

func allocatedBy(operation func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	operation()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func serveObservedResponse(t *testing.T, observer *UsageObserver, observedBody []byte) *firstByteRecorder {
	t.Helper()
	recorder := &firstByteRecorder{ResponseRecorder: httptest.NewRecorder(), startedAt: time.Now()}
	observer.ObserveDownstreamResponseEntity(RelayUsageObservation{
		StatusCode: http.StatusAccepted, Body: observedBody,
	})
	recorder.WriteHeader(http.StatusAccepted)
	_, _ = recorder.Write([]byte("unchanged"))
	return recorder
}

func TestRelayUsageObserverPreservesAuthWithoutLoggingIt(t *testing.T) {
	var logs bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previousOutput)
	queue := realtime.NewRelayQueue(1)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "producer-auth", Start: 1, End: 1})
	observer.ObserveAuthenticatedUpstreamRequest(RelayUsageObservation{
		Headers: http.Header{"Authorization": {"Bearer secret-token"}},
	})

	event := receiveEnvelopes(t, queue, 1)[0]
	if event.Headers.Get("Authorization") != "Bearer secret-token" {
		t.Fatalf("final auth header not preserved in capture: %#v", event.Headers)
	}
	if strings.Contains(logs.String(), "secret-token") {
		t.Fatalf("authentication value leaked to logs: %q", logs.String())
	}
}

func TestUsageObserverZeroValueIsNoop(t *testing.T) {
	var observer UsageObserver
	observer.ObserveClientRequest(RelayUsageObservation{Body: []byte("ignored")})
	var absent *UsageObserver
	absent.ObserveClientRequest(RelayUsageObservation{Body: []byte("ignored")})
}

func TestUsageObserverRequestPathHasNoCallbackOrInterfaceFields(t *testing.T) {
	typeOfObserver := reflect.TypeOf(UsageObserver{})
	for index := range typeOfObserver.NumField() {
		field := typeOfObserver.Field(index)
		if field.Type.Kind() == reflect.Func || field.Type.Kind() == reflect.Interface {
			t.Fatalf("request path field %s has uncontrolled type %v", field.Name, field.Type)
		}
	}
	constructor := reflect.TypeOf(NewUsageObserver)
	if constructor.NumIn() != 2 || constructor.In(0) != reflect.TypeOf((*realtime.RelayQueue)(nil)) ||
		constructor.In(1) != reflect.TypeOf(UsageSequenceLease{}) {
		t.Fatalf("constructor accepts uncontrolled dependencies: %v", constructor)
	}
}

func TestNewUsageObserverValidatesConcreteLease(t *testing.T) {
	queue := realtime.NewRelayQueue(1)
	tests := []struct {
		name  string
		queue *realtime.RelayQueue
		lease UsageSequenceLease
	}{
		{name: "nil queue", lease: UsageSequenceLease{ProducerID: "p", Start: 1, End: 1}},
		{name: "zero queue", queue: &realtime.RelayQueue{}, lease: UsageSequenceLease{ProducerID: "p", Start: 1, End: 1}},
		{name: "empty producer", queue: queue, lease: UsageSequenceLease{Start: 1, End: 1}},
		{name: "zero start", queue: queue, lease: UsageSequenceLease{ProducerID: "p", End: 1}},
		{name: "reversed range", queue: queue, lease: UsageSequenceLease{ProducerID: "p", Start: 2, End: 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if observer, err := NewUsageObserver(test.queue, test.lease); err == nil || observer != nil {
				t.Fatalf("NewUsageObserver() = %#v, %v; want nil observer and non-nil error", observer, err)
			}
		})
	}
}

func TestRelayUsageObserverMaxUint64DoesNotWrapOrDuplicate(t *testing.T) {
	queue := realtime.NewRelayQueue(2)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{
		ProducerID: "producer-max", Start: math.MaxUint64, End: math.MaxUint64,
	})
	observer.ObserveClientRequest(RelayUsageObservation{})
	startedAt := time.Now().UTC()
	observer.ObserveAuthenticatedUpstreamRequest(RelayUsageObservation{
		Headers: http.Header{"Authorization": {"Bearer must-not-escape"}}, Body: []byte("secret"),
	})
	finishedAt := time.Now().UTC()

	event := receiveEnvelopes(t, queue, 1)[0]
	if event.Sequence != math.MaxUint64 || event.EnvelopeID != "producer-max:18446744073709551615" {
		t.Fatalf("max sequence envelope = %#v", event)
	}
	assertLeaseExhaustedGap(t, queue.IrrecoverableGaps(), "producer-max", startedAt, finishedAt)
}

func assertLeaseExhaustedGap(t *testing.T, gaps []realtime.SequenceGap, producerID string, startedAt, finishedAt time.Time) {
	t.Helper()
	if len(gaps) != 1 {
		t.Fatalf("lease gaps = %#v, want one metadata-only gap", gaps)
	}
	gap := gaps[0]
	if gap.ProducerID != producerID || gap.SourceID != RelayUsageSource || gap.SequenceStart != 0 || gap.SequenceEnd != 0 {
		t.Fatalf("lease gap identity/range = %#v", gap)
	}
	if gap.Recoverable || gap.Exact || gap.Reason != RelayUsageSequenceLeaseExhaustedReason {
		t.Fatalf("lease gap flags/reason = %#v", gap)
	}
	if gap.From.Before(startedAt) || gap.To.After(finishedAt) || !gap.From.Equal(gap.To) {
		t.Fatalf("lease gap time = %#v, want within [%v,%v]", gap, startedAt, finishedAt)
	}
}
