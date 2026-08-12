package runtime

import (
	"context"
	"fmt"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
)

func parseCodexOriginalExporter(ctx context.Context, data []byte) (otel.OriginalExporterSnapshot, error) {
	parsed, err := overlay.DecodeCodexOriginalExporters(data)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	sources := map[otel.Signal]*overlay.CodexExporterConfig{
		otel.SignalLogs: parsed.Logs, otel.SignalTraces: parsed.Traces, otel.SignalMetrics: parsed.Metrics,
	}
	configs := make(map[otel.Signal]otel.DestinationConfig, len(sources))
	for signal, source := range sources {
		if source == nil {
			continue
		}
		config, err := codexDestinationConfig(ctx, source)
		if err != nil {
			return otel.OriginalExporterSnapshot{}, fmt.Errorf("freeze Codex %s exporter: %w", signal, err)
		}
		configs[signal] = config
	}
	return buildOriginalExporterSnapshot(configs)
}

func codexDestinationConfig(ctx context.Context, source *overlay.CodexExporterConfig) (otel.DestinationConfig, error) {
	tls, err := loadOriginalTLS(ctx, originalTLSFiles{
		ca: source.TLS.CAFile, cert: source.TLS.ClientCertFile, key: source.TLS.ClientKeyFile,
	})
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	return newOriginalDestinationConfig(originalDestinationInput{
		protocol: source.Protocol, endpoint: source.Endpoint,
		contentType: source.ContentType, headers: source.Headers, tls: tls,
	})
}
