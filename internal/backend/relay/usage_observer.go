package relay

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cursor/internal/usage/realtime"
)

const (
	// RelayUsageSource identifies evidence captured on the local relay path.
	RelayUsageSource = "relay"
	// RelayUsageStatusCodeAttribute preserves the HTTP status in an envelope.
	RelayUsageStatusCodeAttribute = "http.status_code"
	// RelayUsageSequenceLeaseExhaustedReason identifies unavailable producer identity.
	RelayUsageSequenceLeaseExhaustedReason = "producer_sequence_lease_exhausted"
)

// RelayUsageStage is one exact request/response transport boundary.
type RelayUsageStage string

const (
	RelayUsageStageClientRequest                RelayUsageStage = "client_request"
	RelayUsageStageAuthenticatedUpstreamRequest RelayUsageStage = "authenticated_upstream_request"
	RelayUsageStageUpstreamResponseEntity       RelayUsageStage = "upstream_response_entity"
	RelayUsageStageDownstreamResponseEntity     RelayUsageStage = "downstream_response_entity"
)

// RelayUsageObservation is a pure adapter input. Mutable values are copied
// before they cross the TrySubmit boundary.
type RelayUsageObservation struct {
	SessionID       string
	RequestID       string
	AttemptID       string
	StatusCode      int
	Headers         http.Header
	Body            []byte
	ContentType     string
	ContentEncoding string
}

// UsageSequenceLease is one pre-reserved in-memory producer sequence range.
type UsageSequenceLease struct {
	ProducerID string
	Start      uint64
	End        uint64
}

// UsageObserver sends immutable relay evidence to a nonblocking sink. Its zero
// value is a no-op so capture availability never changes relay behavior.
type UsageObserver struct {
	queue      *realtime.RelayQueue
	producerID string
	next       atomic.Uint64
	end        uint64
	exhausted  atomic.Bool
}

// NewUsageObserver validates and owns one bounded request-path lease.
func NewUsageObserver(queue *realtime.RelayQueue, lease UsageSequenceLease) (*UsageObserver, error) {
	producerID := strings.TrimSpace(lease.ProducerID)
	if queue == nil || !queue.Ready() {
		return nil, fmt.Errorf("relay usage queue is required")
	}
	if producerID == "" {
		return nil, fmt.Errorf("relay usage producer ID is required")
	}
	if lease.Start == 0 || lease.Start > lease.End {
		return nil, fmt.Errorf("relay usage sequence lease is invalid")
	}
	observer := &UsageObserver{queue: queue, producerID: producerID, end: lease.End}
	observer.next.Store(lease.Start)
	return observer, nil
}

// ObserveClientRequest captures bytes and headers received from the client.
func (observer *UsageObserver) ObserveClientRequest(value RelayUsageObservation) {
	observer.submit(RelayUsageStageClientRequest, value)
}

// ObserveAuthenticatedUpstreamRequest captures the final request after auth.
func (observer *UsageObserver) ObserveAuthenticatedUpstreamRequest(value RelayUsageObservation) {
	observer.submit(RelayUsageStageAuthenticatedUpstreamRequest, value)
}

// ObserveUpstreamResponseEntity captures upstream transport entity bytes.
func (observer *UsageObserver) ObserveUpstreamResponseEntity(value RelayUsageObservation) {
	observer.submit(RelayUsageStageUpstreamResponseEntity, value)
}

// ObserveDownstreamResponseEntity captures the exact bytes sent to the client.
func (observer *UsageObserver) ObserveDownstreamResponseEntity(value RelayUsageObservation) {
	observer.submit(RelayUsageStageDownstreamResponseEntity, value)
}

func (observer *UsageObserver) submit(stage RelayUsageStage, value RelayUsageObservation) {
	if observer == nil || observer.queue == nil {
		return
	}
	occurredAt := time.Now().UTC()
	sequence, ok := observer.takeSequence()
	if !ok {
		observer.recordSequenceLeaseExhausted(occurredAt)
		return
	}
	metadata := observer.buildEnvelopeMetadata(stage, sequence, occurredAt, value)
	observer.queue.TrySubmitFactory(metadata, func() realtime.CaptureEnvelope {
		return ownRelayUsageEvidence(metadata, value)
	})
}

func (observer *UsageObserver) takeSequence() (uint64, bool) {
	for !observer.exhausted.Load() {
		current := observer.next.Load()
		if current == observer.end {
			if observer.exhausted.CompareAndSwap(false, true) {
				return current, true
			}
			continue
		}
		if observer.next.CompareAndSwap(current, current+1) {
			return current, true
		}
	}
	return 0, false
}

func (observer *UsageObserver) buildEnvelopeMetadata(stage RelayUsageStage, sequence uint64, occurredAt time.Time, value RelayUsageObservation) realtime.CaptureEnvelope {
	return realtime.CaptureEnvelope{
		EnvelopeID: observer.producerID + ":" + strconv.FormatUint(sequence, 10),
		ProducerID: observer.producerID, Sequence: sequence, Source: RelayUsageSource, Kind: string(stage),
		SessionID: value.SessionID, RequestID: value.RequestID, AttemptID: value.AttemptID,
		OccurredAt: occurredAt, Attributes: relayUsageAttributes(value.StatusCode),
		ContentType: value.ContentType, ContentEncoding: value.ContentEncoding,
	}
}

func ownRelayUsageEvidence(metadata realtime.CaptureEnvelope, value RelayUsageObservation) realtime.CaptureEnvelope {
	metadata.Headers = value.Headers.Clone()
	metadata.Payload = bytes.Clone(value.Body)
	return metadata
}

func relayUsageAttributes(statusCode int) map[string]string {
	if statusCode == 0 {
		return nil
	}
	return map[string]string{RelayUsageStatusCodeAttribute: strconv.Itoa(statusCode)}
}

func (observer *UsageObserver) recordSequenceLeaseExhausted(occurredAt time.Time) {
	gap := realtime.SequenceGap{
		ProducerID: observer.producerID, SourceID: RelayUsageSource,
		From: occurredAt, To: occurredAt,
		Recoverable: false, Reason: RelayUsageSequenceLeaseExhaustedReason, Exact: false,
	}
	observer.queue.RecordGap(gap)
}
