package realtime

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"cursor/internal/usage"
)

const otelFactSource = "otel"

type evidenceRank struct {
	priority int
	at       time.Time
	tie      string
}

type rankedString struct {
	value string
	rank  evidenceRank
	known bool
}

type rankedInt struct {
	value int64
	rank  evidenceRank
	known bool
}

type rankedTokens struct {
	input, read, write, write5m, write1h, writeUnknown rankedInt
	output, reasoning                                  rankedInt
}

type commonFactEvidence struct {
	provider, model, status rankedString
	tokens                  rankedTokens
}

type sessionFactEvidence struct {
	id        string
	startedAt time.Time
	endedAt   time.Time
}

type requestFactEvidence struct {
	id        string
	sessionID rankedString
	common    commonFactEvidence
	startedAt time.Time
	endedAt   time.Time
}

type attemptFactEvidence struct {
	id                           string
	requestID                    rankedString
	common                       commonFactEvidence
	billingSurface, region, tier rankedString
	httpStatus                   rankedInt
	startedAt                    time.Time
	endedAt                      time.Time
}

type factHierarchy struct {
	source                     string
	sessions                   map[string]*sessionFactEvidence
	requests                   map[string]*requestFactEvidence
	attempts                   map[string]*attemptFactEvidence
	sessionOrder, requestOrder []string
	attemptOrder               []string
}

func mapFactHierarchy(source string, records []SemanticRecord) ([]usage.Session, []usage.LogicalRequest, []usage.NetworkAttempt, error) {
	if source != usage.SourceRelay && source != otelFactSource {
		return nil, nil, nil, nil
	}
	hierarchy := newFactHierarchy(source)
	for _, record := range records {
		provider, err := parseProviderEvidence(record)
		if err != nil {
			return nil, nil, nil, err
		}
		wire, err := parseWireEvidence(record)
		if err != nil {
			return nil, nil, nil, err
		}
		hierarchy.mergeRecord(record, provider, wire)
	}
	hierarchy.resolveAttemptParents()
	return hierarchy.buildSessions(), hierarchy.buildRequests(), hierarchy.buildAttempts(), nil
}

func newFactHierarchy(source string) *factHierarchy {
	return &factHierarchy{source: source, sessions: make(map[string]*sessionFactEvidence),
		requests: make(map[string]*requestFactEvidence), attempts: make(map[string]*attemptFactEvidence)}
}

func (hierarchy *factHierarchy) mergeRecord(record SemanticRecord, provider providerEvidence, wire wireEvidence) {
	relationRank := relationEvidenceRank(record)
	providerRank := recordEvidenceRank(record, provider.present)
	if record.SessionID != "" {
		hierarchy.ensureSession(record.SessionID, record.OccurredAt)
	}
	if record.RequestID != "" {
		request := hierarchy.ensureRequest(record.RequestID, record.OccurredAt)
		request.sessionID.merge(record.SessionID, relationRank)
	}
	if record.AttemptID != "" {
		attempt := hierarchy.ensureAttempt(record.AttemptID, record.OccurredAt)
		requestID := attemptRequestID(record)
		attempt.requestID.merge(requestID, relationRank)
		attempt.mergeProvider(provider, providerRank)
		attempt.httpStatus.merge(wire.httpStatus, relationRank)
		if requestID != "" {
			request := hierarchy.ensureRequest(requestID, record.OccurredAt)
			request.sessionID.merge(record.SessionID, relationRank)
			request.common.merge(provider, providerRank)
		}
		return
	}
	if record.RequestID != "" {
		hierarchy.requests[record.RequestID].common.merge(provider, providerRank)
	}
}

func (hierarchy *factHierarchy) resolveAttemptParents() {
	for _, id := range hierarchy.attemptOrder {
		attempt := hierarchy.attempts[id]
		if !attempt.requestID.known {
			attempt.requestID.merge(syntheticRequestID(hierarchy.source, attempt.id), evidenceRank{})
		}
		request := hierarchy.ensureRequest(attempt.requestID.value, attempt.startedAt)
		touchRange(&request.startedAt, &request.endedAt, attempt.endedAt)
		request.common.mergeCommon(attempt.common)
	}
}

func (hierarchy *factHierarchy) ensureSession(id string, at time.Time) *sessionFactEvidence {
	if existing := hierarchy.sessions[id]; existing != nil {
		touchRange(&existing.startedAt, &existing.endedAt, at)
		return existing
	}
	result := &sessionFactEvidence{id: id}
	touchRange(&result.startedAt, &result.endedAt, at)
	hierarchy.sessions[id] = result
	hierarchy.sessionOrder = append(hierarchy.sessionOrder, id)
	return result
}

func (hierarchy *factHierarchy) ensureRequest(id string, at time.Time) *requestFactEvidence {
	if existing := hierarchy.requests[id]; existing != nil {
		touchRange(&existing.startedAt, &existing.endedAt, at)
		return existing
	}
	result := &requestFactEvidence{id: id}
	touchRange(&result.startedAt, &result.endedAt, at)
	hierarchy.requests[id] = result
	hierarchy.requestOrder = append(hierarchy.requestOrder, id)
	return result
}

func (hierarchy *factHierarchy) ensureAttempt(id string, at time.Time) *attemptFactEvidence {
	if existing := hierarchy.attempts[id]; existing != nil {
		touchRange(&existing.startedAt, &existing.endedAt, at)
		return existing
	}
	result := &attemptFactEvidence{id: id}
	touchRange(&result.startedAt, &result.endedAt, at)
	hierarchy.attempts[id] = result
	hierarchy.attemptOrder = append(hierarchy.attemptOrder, id)
	return result
}

func (hierarchy *factHierarchy) buildSessions() []usage.Session {
	result := make([]usage.Session, 0, len(hierarchy.sessionOrder))
	for _, id := range hierarchy.sessionOrder {
		value := hierarchy.sessions[id]
		result = append(result, usage.Session{ID: id, SourceID: hierarchy.source, NativeID: id,
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: value.startedAt.UTC(), EndedAt: value.endedAt.UTC()})
	}
	return result
}

func (hierarchy *factHierarchy) buildRequests() []usage.LogicalRequest {
	result := make([]usage.LogicalRequest, 0, len(hierarchy.requestOrder))
	for _, id := range hierarchy.requestOrder {
		value := hierarchy.requests[id]
		result = append(result, usage.LogicalRequest{ID: id, SessionID: value.sessionID.value,
			SourceID: hierarchy.source, NativeID: id, Provider: value.common.provider.value,
			Model: value.common.model.value, Status: value.common.status.value,
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: value.startedAt.UTC(),
			EndedAt: value.endedAt.UTC(), TokenUsage: value.common.tokens.value()})
	}
	return result
}

func (hierarchy *factHierarchy) buildAttempts() []usage.NetworkAttempt {
	result := make([]usage.NetworkAttempt, 0, len(hierarchy.attemptOrder))
	for _, id := range hierarchy.attemptOrder {
		value := hierarchy.attempts[id]
		result = append(result, usage.NetworkAttempt{ID: id, RequestID: value.requestID.value,
			SourceID: hierarchy.source, Provider: value.common.provider.value, Model: value.common.model.value,
			Status: value.common.status.value, BillingSurface: value.billingSurface.value,
			Region: value.region.value, Tier: value.tier.value, AttemptNumber: stableAttemptNumber(id),
			HTTPStatus:   int(value.httpStatus.value),
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: value.startedAt.UTC(),
			EndedAt: value.endedAt.UTC(), TokenUsage: value.common.tokens.value()})
	}
	return result
}

func (attempt *attemptFactEvidence) mergeProvider(value providerEvidence, rank evidenceRank) {
	attempt.common.merge(value, rank)
	attempt.billingSurface.merge(value.billingSurface, rank)
	attempt.region.merge(value.region, rank)
	attempt.tier.merge(value.tier, rank)
}

func (target *commonFactEvidence) merge(value providerEvidence, rank evidenceRank) {
	if !value.present {
		return
	}
	target.provider.merge(value.provider, rank)
	target.model.merge(value.model, rank)
	target.status.merge(value.status, rank)
	target.tokens.merge(value.tokens, rank)
}

func (target *commonFactEvidence) mergeCommon(value commonFactEvidence) {
	target.provider.mergeRanked(value.provider)
	target.model.mergeRanked(value.model)
	target.status.mergeRanked(value.status)
	target.tokens.mergeRanked(value.tokens)
}

func (target *rankedString) merge(value string, rank evidenceRank) {
	if value == "" || (target.known && !rank.betterThan(target.rank)) {
		return
	}
	target.value, target.rank, target.known = value, rank, true
}

func (target *rankedString) mergeRanked(value rankedString) {
	if value.known {
		target.merge(value.value, value.rank)
	}
}

func (target *rankedInt) merge(value *int64, rank evidenceRank) {
	if value == nil || (target.known && !rank.betterThan(target.rank)) {
		return
	}
	target.value, target.rank, target.known = *value, rank, true
}

func syntheticRequestID(source, attemptID string) string {
	sum := sha256.Sum256([]byte("realtime-request-parent\x00" + source + "\x00" + attemptID))
	return "sha256:" + hex.EncodeToString(sum[:])
}
