package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

type originalExporterSignal struct {
	value otel.Signal
	env   string
	path  string
}

type originalDestinationInput struct {
	protocol, endpoint, contentType string
	headers                         map[string]string
	tls                             realtime.TLSSnapshot
}

var originalExporterSignals = []originalExporterSignal{
	{value: otel.SignalLogs, env: "LOGS", path: "logs"},
	{value: otel.SignalTraces, env: "TRACES", path: "traces"},
	{value: otel.SignalMetrics, env: "METRICS", path: "metrics"},
}

// OriginalExporterSnapshotLoader reads the pre-overlay bytes and freezes all
// referenced TLS files before the receiver applies a new overlay generation.
type OriginalExporterSnapshotLoader struct {
	manager *overlay.Manager
}

func NewOriginalExporterSnapshotLoader(manager *overlay.Manager) (*OriginalExporterSnapshotLoader, error) {
	if manager == nil {
		return nil, errors.New("original exporter snapshot loader requires overlay manager")
	}
	return &OriginalExporterSnapshotLoader{manager: manager}, nil
}

func (loader *OriginalExporterSnapshotLoader) Load(ctx context.Context, source overlay.Source) (otel.OriginalExporterSnapshot, error) {
	if loader == nil || loader.manager == nil {
		return otel.OriginalExporterSnapshot{}, errors.New("original exporter snapshot loader is not configured")
	}
	if ctx == nil {
		return otel.OriginalExporterSnapshot{}, errors.New("original exporter snapshot context is required")
	}
	if err := ctx.Err(); err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	original, err := loader.manager.ReadOriginalConfigContext(ctx, source)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, fmt.Errorf("read %s original exporter: %w", source, err)
	}
	if !original.Exists {
		return emptyOriginalExporterSnapshot()
	}
	return ParseOriginalExporterSnapshot(ctx, source, original.Data)
}

// LoadAll snapshots both tools without merging same-signal destinations.
func (loader *OriginalExporterSnapshotLoader) LoadAll(ctx context.Context) (otel.OriginalExporterSnapshot, error) {
	claude, err := loader.Load(ctx, overlay.Claude)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	codex, err := loader.Load(ctx, overlay.Codex)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	return combineOriginalExporterSnapshots(claude, codex)
}

func combineOriginalExporterSnapshots(claude, codex otel.OriginalExporterSnapshot) (otel.OriginalExporterSnapshot, error) {
	return otel.NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]otel.OriginalExporterSnapshot{
		overlay.Claude: claude,
		overlay.Codex:  codex,
	})
}

// ParseOriginalExporterSnapshot parses detached original config bytes and
// creates an immutable fan-out transport snapshot.
func ParseOriginalExporterSnapshot(ctx context.Context, source overlay.Source, data []byte) (otel.OriginalExporterSnapshot, error) {
	if ctx == nil {
		return otel.OriginalExporterSnapshot{}, errors.New("original exporter snapshot context is required")
	}
	if err := ctx.Err(); err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	if len(data) > overlay.OriginalExporterConfigLimit {
		return otel.OriginalExporterSnapshot{}, errors.New("original exporter config exceeds size limit")
	}
	switch source {
	case overlay.Claude:
		return parseClaudeOriginalExporter(ctx, data)
	case overlay.Codex:
		return parseCodexOriginalExporter(ctx, data)
	default:
		return otel.OriginalExporterSnapshot{}, fmt.Errorf("unknown original exporter source %q", source)
	}
}

func buildOriginalExporterSnapshot(configs map[otel.Signal]otel.DestinationConfig) (otel.OriginalExporterSnapshot, error) {
	destinations := make(map[otel.Signal]otel.Destination, len(configs))
	for signal, config := range configs {
		if err := validateOriginalEndpoint(config.Protocol, config.Endpoint); err != nil {
			return otel.OriginalExporterSnapshot{}, err
		}
		destination, err := otel.NewDestination(config)
		if err != nil {
			return otel.OriginalExporterSnapshot{}, err
		}
		destinations[signal] = destination
	}
	return otel.NewOriginalExporterSnapshot(otel.Destination{}, destinations)
}

func emptyOriginalExporterSnapshot() (otel.OriginalExporterSnapshot, error) {
	return otel.NewOriginalExporterSnapshot(otel.Destination{}, nil)
}

func validateOriginalEndpoint(protocol, endpoint string) error {
	raw := strings.TrimSpace(endpoint)
	if protocol == "grpc" && !strings.Contains(raw, "://") {
		raw = "//" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("original exporter endpoint is invalid")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("original exporter endpoint query and fragment are unsupported")
	}
	if protocol == "http" && parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("original HTTP exporter endpoint scheme is unsupported")
	}
	if protocol == "grpc" && parsed.Scheme != "" && parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "grpc" && parsed.Scheme != "grpcs" {
		return errors.New("original gRPC exporter endpoint scheme is unsupported")
	}
	return nil
}

func destinationHeaders(protocol string, values map[string]string) (http.Header, map[string][]string, error) {
	if len(values) == 0 {
		return nil, nil, nil
	}
	seen := make(map[string]struct{}, len(values))
	for key := range values {
		canonical := strings.ToLower(key)
		if _, exists := seen[canonical]; exists {
			return nil, nil, errors.New("original exporter headers contain duplicate names")
		}
		seen[canonical] = struct{}{}
	}
	if protocol == "grpc" {
		metadata := make(map[string][]string, len(values))
		for key, value := range values {
			metadata[key] = []string{value}
		}
		return nil, metadata, nil
	}
	headers := make(http.Header, len(values))
	for key, value := range values {
		headers.Set(key, value)
	}
	return headers, nil, nil
}

func newOriginalDestinationConfig(input originalDestinationInput) (otel.DestinationConfig, error) {
	headers, metadata, err := destinationHeaders(input.protocol, input.headers)
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	return otel.DestinationConfig{Protocol: input.protocol, Endpoint: input.endpoint,
		Headers: headers, Metadata: metadata, ContentType: input.contentType, TLS: input.tls}, nil
}
