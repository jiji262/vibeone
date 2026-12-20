package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync"

	"cursor/internal/usage"
)

const adapterIdentityWindowSize = 1024

// Adapter maps immutable capture envelopes onto the Phase 1 ingest contract.
type AdapterConfig struct {
	SummaryOnly    bool
	Ingest         IngestClient
	Evidence       EvidenceStore
	DiagnosticGaps DiagnosticGapRecorder
}

// Adapter maps durable capture envelopes to local usage persistence.
type Adapter struct {
	summaryOnly    bool
	client         IngestClient
	evidence       EvidenceStore
	diagnosticGaps DiagnosticGapRecorder
	mu             sync.Mutex
	seen           map[string]struct{}
	seenRing       []string
	seenNext       int
}

type mappedFact struct {
	envelope   CaptureEnvelope
	record     SemanticRecord
	identity   string
	artifactID string
	index      int
	sequence   int64
}

func NewAdapter(client IngestClient, evidence ...EvidenceStore) *Adapter {
	config := AdapterConfig{Ingest: client}
	if len(evidence) != 0 {
		config.Evidence = evidence[0]
	}
	return NewAdapterWithConfig(config)
}

// NewAdapterWithConfig enables optional durable diagnostic-gap persistence.
func NewAdapterWithConfig(config AdapterConfig) *Adapter {
	return &Adapter{summaryOnly: config.SummaryOnly, client: config.Ingest, evidence: config.Evidence,
		diagnosticGaps: config.DiagnosticGaps, seen: make(map[string]struct{})}
}

// Ingest persists raw evidence before facts and remembers only committed IDs.
func (adapter *Adapter) Ingest(ctx context.Context, envelope CaptureEnvelope) error {
	envelope = NewOwnedEnvelope(envelope)
	if isDiagnosticGapEnvelope(envelope) {
		return adapter.ingestDiagnosticGap(ctx, envelope)
	}
	if adapter.client == nil {
		return fmt.Errorf("realtime adapter requires ingest client")
	}
	validated, err := mapEnvelope(envelope, nil)
	if err != nil {
		return err
	}
	if adapter.summaryOnly && len(validated.Requests) == 0 && len(validated.Attempts) == 0 && telemetryOnly(envelope) {
		return ctx.Err()
	}
	key := captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID)
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if _, exists := adapter.seen[key]; exists {
		return nil
	}
	artifact, err := adapter.storeEvidence(ctx, envelope)
	if err != nil {
		return err
	}
	batch, err := mapEnvelope(envelope, artifact)
	if err != nil {
		return err
	}
	if err := adapter.client.Ingest(ctx, batch); err != nil {
		return err
	}
	adapter.rememberIdentity(key)
	return nil
}

func (adapter *Adapter) rememberIdentity(key string) {
	adapter.seen[key] = struct{}{}
	if len(adapter.seenRing) < adapterIdentityWindowSize {
		adapter.seenRing = append(adapter.seenRing, key)
		return
	}
	delete(adapter.seen, adapter.seenRing[adapter.seenNext])
	adapter.seenRing[adapter.seenNext] = key
	adapter.seenNext = (adapter.seenNext + 1) % adapterIdentityWindowSize
}

func (adapter *Adapter) storeEvidence(ctx context.Context, envelope CaptureEnvelope) (*usage.Artifact, error) {
	// facts-only:不落盘 transport 级原文证据,语义记录(provider_usage 等)照常入库。
	if !usage.RetainRawEvidence {
		return nil, nil
	}
	if !hasEvidence(envelope) {
		return nil, nil
	}
	if adapter.evidence == nil {
		return nil, fmt.Errorf("realtime adapter requires evidence store for raw capture")
	}
	evidence := evidenceFromEnvelope(envelope)
	artifact, err := adapter.evidence.PutEvidence(ctx, evidence)
	if err != nil {
		return nil, err
	}
	if artifact.ID == "" {
		return nil, fmt.Errorf("evidence store returned empty artifact identity")
	}
	completeArtifact(&artifact, envelope)
	return &artifact, nil
}

func completeArtifact(artifact *usage.Artifact, envelope CaptureEnvelope) {
	artifact.SourceID = envelope.Source
	if artifact.MediaType == "" {
		artifact.MediaType = usage.EvidenceMediaType
	}
	artifact.CapturedAt = envelope.OccurredAt.UTC()
	artifact.CaptureLevel = usage.CaptureLevelTransportFull
}

func hasEvidence(envelope CaptureEnvelope) bool {
	return envelope.Payload != nil || len(envelope.Headers) != 0
}

// MapEnvelope provides deterministic pure mapping for decode/query tests.
func MapEnvelope(envelope CaptureEnvelope) (usage.IngestBatch, error) {
	if isDiagnosticGapEnvelope(envelope) {
		if _, err := decodeDiagnosticGapEnvelope(envelope); err != nil {
			return usage.IngestBatch{}, err
		}
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, nil
	}
	if err := ValidateCaptureEnvelope(envelope); err != nil {
		return usage.IngestBatch{}, err
	}
	artifact, err := mapArtifact(envelope)
	if err != nil {
		return usage.IngestBatch{}, err
	}
	if artifact.ID == "" {
		return mapEnvelope(envelope, nil)
	}
	return mapEnvelope(envelope, &artifact)
}

func mapEnvelope(envelope CaptureEnvelope, artifact *usage.Artifact) (usage.IngestBatch, error) {
	if err := ValidateCaptureEnvelope(envelope); err != nil {
		return usage.IngestBatch{}, err
	}
	sequence, err := usage.CheckedSequence(envelope.Sequence)
	if err != nil {
		return usage.IngestBatch{}, err
	}
	envelope.OccurredAt = envelope.OccurredAt.UTC()
	identity := captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID)
	records := envelopeSemanticRecords(envelope)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete}
	for index, record := range records {
		artifactID := ""
		if artifact != nil {
			artifactID = artifact.ID
		}
		fact := mappedFact{envelope: envelope, record: record, identity: identity,
			artifactID: artifactID, index: index, sequence: sequence}
		batch.Events = append(batch.Events, mapEvent(fact))
		batch.Observations = append(batch.Observations, mapObservation(fact))
	}
	sessions, requests, attempts, err := mapFactHierarchy(envelope.Source, records)
	if err != nil {
		return usage.IngestBatch{}, err
	}
	batch.Sessions, batch.Requests, batch.Attempts = sessions, requests, attempts
	if artifact != nil {
		batch.Artifacts = []usage.Artifact{*artifact}
	}
	if err := usage.ValidateIngestBatch(batch); err != nil {
		return usage.IngestBatch{}, err
	}
	return batch, nil
}

func envelopeSemanticRecords(envelope CaptureEnvelope) []SemanticRecord {
	if len(envelope.Records) != 0 {
		result := cloneSemanticRecords(envelope.Records)
		for index := range result {
			fillSemanticDefaults(&result[index], envelope)
		}
		return result
	}
	return []SemanticRecord{{
		Kind: envelope.Kind, SessionID: envelope.SessionID, RequestID: envelope.RequestID,
		AttemptID: envelope.AttemptID, OccurredAt: envelope.OccurredAt,
		Attributes: cloneStringMap(envelope.Attributes),
	}}
}

func fillSemanticDefaults(record *SemanticRecord, envelope CaptureEnvelope) {
	if record.Kind == "" {
		record.Kind = envelope.Kind
	}
	if record.OccurredAt.IsZero() {
		record.OccurredAt = envelope.OccurredAt
	}
	record.OccurredAt = record.OccurredAt.UTC()
}

func mapArtifact(envelope CaptureEnvelope) (usage.Artifact, error) {
	if !hasEvidence(envelope) {
		return usage.Artifact{}, nil
	}
	content, err := EncodeEvidence(evidenceFromEnvelope(envelope))
	if err != nil {
		return usage.Artifact{}, err
	}
	return usage.Artifact{
		ID: usage.ComputeArtifactID(content), SourceID: envelope.Source,
		MediaType: usage.EvidenceMediaType, SizeBytes: int64(len(content)), Content: content,
		CapturedAt: envelope.OccurredAt.UTC(), CaptureLevel: usage.CaptureLevelTransportFull,
	}, nil
}

func evidenceFromEnvelope(envelope CaptureEnvelope) Evidence {
	return Evidence{
		EnvelopeID: envelope.EnvelopeID, SourceID: envelope.Source,
		ContentType: envelope.ContentType, ContentEncoding: envelope.ContentEncoding,
		CapturedAt: envelope.OccurredAt.UTC(), Body: cloneBytes(envelope.Payload),
		CanonicalHeaders: CanonicalHeaderBytes(envelope.Headers),
	}
}

func mapEvent(fact mappedFact) usage.Event {
	return usage.Event{
		ID: stableFactID("event:"+strconv.Itoa(fact.index), fact.identity), SessionID: fact.record.SessionID,
		RequestID: fact.record.RequestID, AttemptID: fact.record.AttemptID,
		Sequence: fact.sequence, Type: fact.record.Kind,
		At: fact.record.OccurredAt, CaptureLevel: usage.CaptureLevelTransportFull,
		ArtifactID: fact.artifactID,
	}
}

func mapObservation(fact mappedFact) usage.Observation {
	subjectType, subjectID := correlationSubject(fact.record, fact.envelope.EnvelopeID)
	return usage.Observation{
		ID: stableFactID("observation:"+strconv.Itoa(fact.index), fact.identity), SourceID: fact.envelope.Source,
		SubjectType: subjectType, SubjectID: subjectID, Kind: fact.record.Kind,
		ObservedAt: fact.record.OccurredAt, CaptureLevel: usage.CaptureLevelTransportFull,
		ArtifactID: fact.artifactID,
	}
}

func correlationSubject(record SemanticRecord, envelopeID string) (string, string) {
	if record.AttemptID != "" {
		return "attempt", record.AttemptID
	}
	if record.RequestID != "" {
		return "request", record.RequestID
	}
	if record.SessionID != "" {
		return "session", record.SessionID
	}
	return "envelope", envelopeID
}

func stableFactID(kind, identity string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + identity))
	return "sha256:" + hex.EncodeToString(sum[:])
}
