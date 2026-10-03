package otel

import (
	"errors"
	"strings"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

const (
	FanoutSourceAttribute      = "vibeone.otel.exporter_source"
	FanoutSignalAttribute      = "vibeone.otel.signal"
	FanoutSnapshotAttribute    = "vibeone.otel.exporter_snapshot_id"
	fanoutSourceStateAttribute = "vibeone.otel.exporter_source_state"
	fanoutReencodedAttribute   = "proto_reencoded"
	fanoutSourceKnown          = "known"
	fanoutSourceUnknown        = "unknown"
	fanoutSourceAmbiguous      = "ambiguous"
)

// SnapshotIDFromAttributes 读 capture 的 exporter snapshot id。
// 导出供 internal/usage/runtime 的恢复路径复用。
func SnapshotIDFromAttributes(attributes map[string]string) string {
	return attributes[FanoutSnapshotAttribute]
}

// SourceFromAttributes 读 capture 的 exporter source。
func SourceFromAttributes(attributes map[string]string) string {
	return attributes[FanoutSourceAttribute]
}

// SignalFromAttributes 读 capture 的 OTLP signal。
func SignalFromAttributes(attributes map[string]string) string {
	return attributes[FanoutSignalAttribute]
}

func sourceStateFromAttributes(attributes map[string]string) string {
	return attributes[fanoutSourceStateAttribute]
}

var (
	ErrFanoutSourceUnknown   = errors.New("fanout source is unknown")
	ErrFanoutSourceAmbiguous = errors.New("fanout source is ambiguous")
)

func (planner *FanoutPlanner) resolveDestination(
	signal Signal,
	envelope realtime.CaptureEnvelope,
) (overlay.Source, Destination, bool, error) {
	if !planner.snapshot.sourceAware() {
		destination, ok := planner.snapshot.Destination(signal)
		return "", destination, planner.nonLocal(destination, ok), nil
	}
	if len(planner.snapshot.sourceDestinations) == 0 {
		return "", Destination{}, false, nil
	}
	state := sourceStateFromAttributes(envelope.Attributes)
	switch state {
	case fanoutSourceAmbiguous:
		return "", Destination{}, false, ErrFanoutSourceAmbiguous
	case fanoutSourceUnknown:
		return "", Destination{}, false, ErrFanoutSourceUnknown
	case fanoutSourceKnown:
	default:
		return "", Destination{}, false, ErrFanoutSourceUnknown
	}
	source := overlay.Source(SourceFromAttributes(envelope.Attributes))
	if source != overlay.Claude && source != overlay.Codex {
		return "", Destination{}, false, ErrFanoutSourceUnknown
	}
	destination, ok := planner.snapshot.DestinationFor(source, signal)
	return source, destination, planner.nonLocal(destination, ok), nil
}

func (planner *FanoutPlanner) nonLocal(destination Destination, configured bool) bool {
	if !configured {
		return false
	}
	_, local := planner.localEndpoints[canonicalFanoutEndpoint(destination.endpoint)]
	return !local
}

func (planner *FanoutPlanner) classifySource(records []semanticRecord, trusted overlay.Source) (overlay.Source, string) {
	if !planner.snapshot.sourceAware() {
		return "", ""
	}
	if trusted == overlay.Claude || trusted == overlay.Codex {
		return trusted, ""
	}
	classified, state := classifyExporterSource(records)
	sole, safeFallback := planner.snapshot.soleSource()
	if state == fanoutSourceAmbiguous {
		return "", state
	}
	if !safeFallback || classified != sole {
		return "", fanoutSourceUnknown
	}
	return classified, state
}

func annotateSource(attributes map[string]string, source overlay.Source, state string) {
	if source != "" {
		attributes[FanoutSourceAttribute] = string(source)
		attributes[fanoutSourceStateAttribute] = fanoutSourceKnown
		return
	}
	if state != "" {
		attributes[fanoutSourceStateAttribute] = state
	}
}

// reservedFanoutAttributes 是保留 key:外部 exporter 不许伪造其中任何一个,
// 少剥一个就等于给它留了一条冒充 source/snapshot 的后门。
var reservedFanoutAttributes = []string{
	FanoutSourceAttribute, fanoutSourceStateAttribute, FanoutSignalAttribute,
	FanoutSnapshotAttribute, fanoutReencodedAttribute,
}

func stripReservedFanoutAttributes(records []semanticRecord) {
	for index := range records {
		for _, key := range reservedFanoutAttributes {
			delete(records[index].attributes, key)
		}
	}
}

func classifyExporterSource(records []semanticRecord) (overlay.Source, string) {
	found := make(map[overlay.Source]struct{}, 2)
	unknown := false
	for _, record := range records {
		source, ok := exporterSourceFromAttributes(record.attributes)
		if !ok {
			unknown = true
			continue
		}
		found[source] = struct{}{}
	}
	if len(found) == 1 && !unknown {
		for source := range found {
			return source, ""
		}
	}
	if len(found) > 1 || (len(found) == 1 && unknown) {
		return "", fanoutSourceAmbiguous
	}
	return "", fanoutSourceUnknown
}

func exporterSourceFromAttributes(attributes map[string]string) (overlay.Source, bool) {
	service := strings.ToLower(strings.TrimSpace(attributes["service.name"]))
	switch service {
	case "claude-code", "claude_code":
		return overlay.Claude, true
	case "codex", "openai-codex", "openai.codex", "codex_cli_rs", "codex_exec", "codex_vscode", "codex-app-server":
		return overlay.Codex, true
	default:
		return "", false
	}
}
