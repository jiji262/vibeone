package otel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

const (
	exporterSnapshotCodecVersion = 1
	maxExporterSnapshotBytes     = 28 << 20
	maxExporterDestinations      = 6
	maxExporterHeaderCount       = 64
	maxExporterValuesPerHeader   = 16
	maxExporterHeaderNameBytes   = 256
	maxExporterHeaderValueBytes  = 8 << 10
	maxExporterEndpointBytes     = 8 << 10
	maxExporterTransportBytes    = 512
	maxExporterTLSMaterialBytes  = 1 << 20
)

type exporterSnapshotWire struct {
	Version      int                               `json:"version"`
	SourceAware  bool                              `json:"sourceAware"`
	Destinations []exporterSnapshotDestinationWire `json:"destinations"`
}

type exporterSnapshotDestinationWire struct {
	Source          overlay.Source       `json:"source,omitempty"`
	Signal          Signal               `json:"signal"`
	Protocol        string               `json:"protocol"`
	Endpoint        string               `json:"endpoint"`
	Headers         http.Header          `json:"headers,omitempty"`
	Metadata        map[string][]string  `json:"metadata,omitempty"`
	GRPCMethod      string               `json:"grpcMethod,omitempty"`
	GRPCCompressor  string               `json:"grpcCompressor,omitempty"`
	ContentType     string               `json:"contentType,omitempty"`
	ContentEncoding string               `json:"contentEncoding,omitempty"`
	TLS             realtime.TLSSnapshot `json:"tls"`
}

// MarshalOriginalExporterSnapshot encodes secrets for an owner-only durable
// catalog. Its bytes must never be placed in a CaptureEnvelope.
func MarshalOriginalExporterSnapshot(snapshot OriginalExporterSnapshot) ([]byte, error) {
	wire := exporterSnapshotWire{Version: exporterSnapshotCodecVersion, SourceAware: snapshot.sourceAware()}
	for signal, destination := range snapshot.destinations {
		wire.Destinations = append(wire.Destinations, destinationWire("", signal, destination))
	}
	for key, destination := range snapshot.sourceDestinations {
		wire.Destinations = append(wire.Destinations, destinationWire(key.source, key.signal, destination))
	}
	sort.Slice(wire.Destinations, func(left, right int) bool {
		if wire.Destinations[left].Source != wire.Destinations[right].Source {
			return wire.Destinations[left].Source < wire.Destinations[right].Source
		}
		return wire.Destinations[left].Signal < wire.Destinations[right].Signal
	})
	encoded, err := json.Marshal(wire)
	if err != nil || len(encoded) > maxExporterSnapshotBytes {
		return nil, errors.New("encode original exporter snapshot catalog entry")
	}
	if _, err := UnmarshalOriginalExporterSnapshot(encoded); err != nil {
		return nil, errors.New("validate original exporter snapshot catalog entry")
	}
	return encoded, nil
}

// UnmarshalOriginalExporterSnapshot validates and reconstructs a detached
// immutable snapshot from the owner-only catalog representation.
func UnmarshalOriginalExporterSnapshot(data []byte) (OriginalExporterSnapshot, error) {
	if len(data) == 0 || len(data) > maxExporterSnapshotBytes {
		return OriginalExporterSnapshot{}, errors.New("original exporter snapshot catalog entry is invalid")
	}
	var wire exporterSnapshotWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return OriginalExporterSnapshot{}, errors.New("decode original exporter snapshot catalog entry")
	}
	if err := rejectTrailingSnapshotJSON(decoder); err != nil || wire.Version != exporterSnapshotCodecVersion ||
		len(wire.Destinations) > maxExporterDestinations {
		return OriginalExporterSnapshot{}, errors.New("original exporter snapshot catalog entry is invalid")
	}
	return buildSnapshotFromWire(wire)
}

func destinationWire(source overlay.Source, signal Signal, destination Destination) exporterSnapshotDestinationWire {
	return exporterSnapshotDestinationWire{
		Source: source, Signal: signal, Protocol: destination.protocol, Endpoint: destination.endpoint,
		Headers: cloneHeader(destination.headers), Metadata: cloneMetadata(destination.metadata),
		GRPCMethod: destination.grpcMethod, GRPCCompressor: destination.grpcCompressor,
		ContentType: destination.contentType, ContentEncoding: destination.contentEncoding,
		TLS: cloneTLS(destination.tls),
	}
}

func buildSnapshotFromWire(wire exporterSnapshotWire) (OriginalExporterSnapshot, error) {
	legacy := make(map[Signal]Destination)
	sources := make(map[overlay.Source]map[Signal]Destination)
	seen := make(map[sourceSignalKey]struct{}, len(wire.Destinations))
	for _, encoded := range wire.Destinations {
		destination, err := validateDestinationWire(encoded, wire.SourceAware, seen)
		if err != nil {
			return OriginalExporterSnapshot{}, err
		}
		if !wire.SourceAware {
			legacy[encoded.Signal] = destination
			continue
		}
		if sources[encoded.Source] == nil {
			sources[encoded.Source] = make(map[Signal]Destination)
		}
		sources[encoded.Source][encoded.Signal] = destination
	}
	if !wire.SourceAware {
		return NewOriginalExporterSnapshot(Destination{}, legacy)
	}
	return buildSourceSnapshots(sources)
}

func validateDestinationWire(
	encoded exporterSnapshotDestinationWire,
	sourceAware bool,
	seen map[sourceSignalKey]struct{},
) (Destination, error) {
	if !validSignal(encoded.Signal) || (!sourceAware && encoded.Source != "") ||
		(sourceAware && encoded.Source != overlay.Claude && encoded.Source != overlay.Codex) {
		return Destination{}, errors.New("original exporter snapshot catalog destination is invalid")
	}
	if err := validateDestinationWireLimits(encoded); err != nil {
		return Destination{}, err
	}
	key := sourceSignalKey{source: encoded.Source, signal: encoded.Signal}
	if _, duplicate := seen[key]; duplicate {
		return Destination{}, errors.New("original exporter snapshot catalog destination is duplicated")
	}
	seen[key] = struct{}{}
	return NewDestination(DestinationConfig{
		Protocol: encoded.Protocol, Endpoint: encoded.Endpoint,
		Headers: encoded.Headers, Metadata: encoded.Metadata,
		GRPCMethod: encoded.GRPCMethod, GRPCCompressor: encoded.GRPCCompressor,
		ContentType: encoded.ContentType, ContentEncoding: encoded.ContentEncoding, TLS: encoded.TLS,
	})
}

func validateDestinationWireLimits(encoded exporterSnapshotDestinationWire) error {
	transportBytes := len(encoded.Protocol) + len(encoded.GRPCMethod) + len(encoded.GRPCCompressor) +
		len(encoded.ContentType) + len(encoded.ContentEncoding)
	if len(encoded.Endpoint) > maxExporterEndpointBytes || transportBytes > maxExporterTransportBytes ||
		len(encoded.TLS.ServerName) > maxExporterTransportBytes ||
		len(encoded.TLS.CABundle) > maxExporterTLSMaterialBytes ||
		len(encoded.TLS.ClientCert) > maxExporterTLSMaterialBytes ||
		len(encoded.TLS.ClientKey) > maxExporterTLSMaterialBytes {
		return errors.New("original exporter snapshot catalog destination exceeds limits")
	}
	if !catalogValuesWithinLimits(encoded.Headers) || !catalogValuesWithinLimits(encoded.Metadata) {
		return errors.New("original exporter snapshot catalog transport values exceed limits")
	}
	return nil
}

func catalogValuesWithinLimits(values map[string][]string) bool {
	if len(values) > maxExporterHeaderCount {
		return false
	}
	for name, entries := range values {
		if len(name) > maxExporterHeaderNameBytes || len(entries) > maxExporterValuesPerHeader {
			return false
		}
		for _, value := range entries {
			if len(value) > maxExporterHeaderValueBytes {
				return false
			}
		}
	}
	return true
}

func buildSourceSnapshots(values map[overlay.Source]map[Signal]Destination) (OriginalExporterSnapshot, error) {
	snapshots := make(map[overlay.Source]OriginalExporterSnapshot, len(values))
	for source, destinations := range values {
		snapshot, err := NewOriginalExporterSnapshot(Destination{}, destinations)
		if err != nil {
			return OriginalExporterSnapshot{}, err
		}
		snapshots[source] = snapshot
	}
	return NewSourceAwareOriginalExporterSnapshot(snapshots)
}

func rejectTrailingSnapshotJSON(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("original exporter snapshot catalog entry has trailing data")
	}
	return nil
}

func validSignal(signal Signal) bool {
	return signal == SignalLogs || signal == SignalTraces || signal == SignalMetrics
}
