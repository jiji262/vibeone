package otel

import (
	"fmt"
	"net/http"
	"strings"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"

	"google.golang.org/grpc/metadata"
)

// DestinationConfig is the mutable input used to build an immutable exporter destination.
type DestinationConfig struct {
	Protocol        string
	Endpoint        string
	Headers         http.Header
	Metadata        map[string][]string
	GRPCMethod      string
	GRPCCompressor  string
	ContentType     string
	ContentEncoding string
	TLS             realtime.TLSSnapshot
}

// Destination freezes one original exporter transport. Accessors return copies.
type Destination struct {
	protocol, endpoint, grpcMethod, grpcCompressor string
	contentType, contentEncoding                   string
	headers                                        http.Header
	metadata                                       metadata.MD
	tls                                            realtime.TLSSnapshot
	hasTLS                                         bool
}

// NewDestination validates and owns every mutable input.
func NewDestination(config DestinationConfig) (Destination, error) {
	protocol, err := normalizeDestinationProtocol(config.Protocol)
	if err != nil {
		return Destination{}, err
	}
	if err := validateHeaderValues(config.Headers); err != nil {
		return Destination{}, err
	}
	if err := validateMetadataValues(config.Metadata); err != nil {
		return Destination{}, err
	}
	return Destination{
		protocol: protocol, endpoint: strings.TrimSpace(config.Endpoint),
		grpcMethod: strings.TrimSpace(config.GRPCMethod), grpcCompressor: strings.TrimSpace(config.GRPCCompressor),
		contentType: strings.TrimSpace(config.ContentType), contentEncoding: strings.TrimSpace(config.ContentEncoding),
		headers: cloneHeader(config.Headers), metadata: cloneMetadata(config.Metadata),
		tls: cloneTLS(config.TLS), hasTLS: hasTLSSnapshot(config.TLS),
	}, nil
}

func (destination Destination) Protocol() string        { return destination.protocol }
func (destination Destination) Endpoint() string        { return destination.endpoint }
func (destination Destination) GRPCMethod() string      { return destination.grpcMethod }
func (destination Destination) GRPCCompressor() string  { return destination.grpcCompressor }
func (destination Destination) ContentType() string     { return destination.contentType }
func (destination Destination) ContentEncoding() string { return destination.contentEncoding }
func (destination Destination) Headers() http.Header    { return cloneHeader(destination.headers) }
func (destination Destination) Metadata() metadata.MD   { return cloneMetadata(destination.metadata) }
func (destination Destination) TLS() realtime.TLSSnapshot {
	return cloneTLS(destination.tls)
}

// OriginalExporterSnapshot resolves signal-specific configuration before the generic exporter.
type OriginalExporterSnapshot struct {
	// Map keys enforce one resolved destination for each source and signal.
	destinations       map[Signal]Destination
	sourceDestinations map[sourceSignalKey]Destination
}

type sourceSignalKey struct {
	source overlay.Source
	signal Signal
}

// NewOriginalExporterSnapshot applies per-signal field precedence and freezes the result.
func NewOriginalExporterSnapshot(base Destination, perSignal map[Signal]Destination) (OriginalExporterSnapshot, error) {
	result := OriginalExporterSnapshot{destinations: make(map[Signal]Destination, len(perSignal)+1)}
	for _, signal := range []Signal{SignalLogs, SignalTraces, SignalMetrics} {
		destination := mergeDestination(base, perSignal[signal])
		if destination.empty() {
			continue
		}
		if err := validateResolvedDestination(signal, destination); err != nil {
			return OriginalExporterSnapshot{}, err
		}
		result.destinations[signal] = destination.clone()
	}
	return result, nil
}

// Destination returns a detached value so the snapshot remains immutable.
func (snapshot OriginalExporterSnapshot) Destination(signal Signal) (Destination, bool) {
	destination, ok := snapshot.destinations[signal]
	return destination.clone(), ok
}

// NewSourceAwareOriginalExporterSnapshot combines detached per-tool snapshots without merging them.
func NewSourceAwareOriginalExporterSnapshot(sources map[overlay.Source]OriginalExporterSnapshot) (OriginalExporterSnapshot, error) {
	result := OriginalExporterSnapshot{sourceDestinations: make(map[sourceSignalKey]Destination)}
	for source, snapshot := range sources {
		if source != overlay.Claude && source != overlay.Codex {
			return OriginalExporterSnapshot{}, fmt.Errorf("unsupported original exporter source %q", source)
		}
		if snapshot.sourceAware() {
			return OriginalExporterSnapshot{}, fmt.Errorf("original exporter source %q is already source-aware", source)
		}
		for signal, destination := range snapshot.destinations {
			result.sourceDestinations[sourceSignalKey{source: source, signal: signal}] = destination.clone()
		}
	}
	return result, nil
}

// DestinationFor resolves one source and signal without falling back across tools.
func (snapshot OriginalExporterSnapshot) DestinationFor(source overlay.Source, signal Signal) (Destination, bool) {
	destination, ok := snapshot.sourceDestinations[sourceSignalKey{source: source, signal: signal}]
	return destination.clone(), ok
}

func (snapshot OriginalExporterSnapshot) sourceAware() bool {
	return snapshot.sourceDestinations != nil
}

func (snapshot OriginalExporterSnapshot) soleSource() (overlay.Source, bool) {
	var result overlay.Source
	for key := range snapshot.sourceDestinations {
		if result == "" {
			result = key.source
			continue
		}
		if result != key.source {
			return "", false
		}
	}
	return result, result != ""
}

func mergeDestination(base, override Destination) Destination {
	result := base.clone()
	if override.protocol != "" {
		result.protocol = override.protocol
	}
	if override.endpoint != "" {
		result.endpoint = override.endpoint
	}
	if override.grpcMethod != "" {
		result.grpcMethod = override.grpcMethod
	}
	if override.grpcCompressor != "" {
		result.grpcCompressor = override.grpcCompressor
	}
	if override.contentType != "" {
		result.contentType = override.contentType
	}
	if override.contentEncoding != "" {
		result.contentEncoding = override.contentEncoding
	}
	if override.headers != nil {
		result.headers = cloneHeader(override.headers)
	}
	if override.metadata != nil {
		result.metadata = cloneMetadata(override.metadata)
	}
	if override.hasTLS {
		result.tls, result.hasTLS = cloneTLS(override.tls), true
	}
	return result
}

func (destination Destination) empty() bool {
	return destination.protocol == "" && destination.endpoint == "" && destination.grpcMethod == "" &&
		destination.headers == nil && destination.metadata == nil && !destination.hasTLS
}

func (destination Destination) clone() Destination {
	destination.headers = cloneHeader(destination.headers)
	destination.metadata = cloneMetadata(destination.metadata)
	destination.tls = cloneTLS(destination.tls)
	return destination
}

func normalizeDestinationProtocol(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case "http", "http/json", "http/protobuf", "otlp/http":
		return "http", nil
	case "grpc", "otlp/grpc":
		return "grpc", nil
	default:
		return "", fmt.Errorf("unsupported original exporter protocol %q", value)
	}
}

func cloneHeader(source http.Header) http.Header {
	if source == nil {
		return nil
	}
	return source.Clone()
}

func cloneMetadata(source map[string][]string) metadata.MD {
	if source == nil {
		return nil
	}
	result := make(metadata.MD, len(source))
	for key, values := range source {
		result[strings.ToLower(key)] = append([]string(nil), values...)
	}
	return result
}

func cloneTLS(source realtime.TLSSnapshot) realtime.TLSSnapshot {
	result := source
	result.CABundle = append([]byte(nil), source.CABundle...)
	result.ClientCert = append([]byte(nil), source.ClientCert...)
	result.ClientKey = append([]byte(nil), source.ClientKey...)
	return result
}
