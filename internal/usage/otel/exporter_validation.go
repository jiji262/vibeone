package otel

import (
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/net/http/httpguts"
)

func validateResolvedDestination(signal Signal, destination Destination) error {
	if destination.protocol == "" || destination.endpoint == "" {
		return fmt.Errorf("original exporter %s requires protocol and endpoint", signal)
	}
	if destination.protocol == "http" && !supportedHTTPContentType(destination.contentType) {
		return fmt.Errorf("original exporter %s HTTP content type is unsupported", signal)
	}
	if destination.protocol == "http" && !supportedHTTPContentEncoding(destination.contentEncoding) {
		return fmt.Errorf("original exporter %s HTTP content encoding is unsupported", signal)
	}
	if destination.protocol == "grpc" && destination.grpcMethod != "" && destination.grpcMethod != signal.grpcMethod() {
		return fmt.Errorf("original exporter %s gRPC method does not match signal", signal)
	}
	if destination.protocol == "grpc" && !supportedGRPCCompressor(destination.grpcCompressor) {
		return fmt.Errorf("original exporter %s gRPC compressor is unsupported", signal)
	}
	return nil
}

func supportedHTTPContentType(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "application/json", "application/x-protobuf", "application/protobuf":
		return true
	default:
		return false
	}
}

func supportedHTTPContentEncoding(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "identity", "gzip":
		return true
	default:
		return false
	}
}

func validateHeaderValues(headers http.Header) error {
	seen := make(map[string]struct{}, len(headers))
	for key, values := range headers {
		if !httpguts.ValidHeaderFieldName(key) {
			return fmt.Errorf("invalid original exporter header name")
		}
		canonical := strings.ToLower(key)
		if _, duplicate := seen[canonical]; duplicate {
			return fmt.Errorf("duplicate original exporter header name")
		}
		seen[canonical] = struct{}{}
		if err := validateTransportValues(values); err != nil {
			return fmt.Errorf("invalid original exporter header value")
		}
	}
	return nil
}

func validateMetadataValues(values map[string][]string) error {
	seen := make(map[string]struct{}, len(values))
	for key, entries := range values {
		canonical := strings.ToLower(key)
		if !validGRPCMetadataKey(canonical) || strings.HasPrefix(canonical, "grpc-") {
			return fmt.Errorf("invalid original exporter metadata name")
		}
		if _, duplicate := seen[canonical]; duplicate {
			return fmt.Errorf("duplicate original exporter metadata name")
		}
		seen[canonical] = struct{}{}
		if err := validateTransportValues(entries); err != nil {
			return fmt.Errorf("invalid original exporter metadata value")
		}
	}
	return nil
}

func validateTransportValues(values []string) error {
	for _, value := range values {
		if !httpguts.ValidHeaderFieldValue(value) {
			return fmt.Errorf("invalid transport value")
		}
	}
	return nil
}

func validGRPCMetadataKey(key string) bool {
	if key == "" {
		return false
	}
	for _, character := range key {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') ||
			character == '-' || character == '_' || character == '.' {
			continue
		}
		return false
	}
	return true
}

func supportedGRPCCompressor(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "identity", "gzip":
		return true
	default:
		return false
	}
}
