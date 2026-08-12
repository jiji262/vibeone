package otel

import (
	"bytes"
	"net/http"
	"testing"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

func TestOriginalExporterSnapshotCodecRoundTripsSecretsAndTransports(t *testing.T) {
	claude := snapshotWithDestination(t, SignalLogs, mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://claude.example/v1/logs",
		ContentType: "application/json", ContentEncoding: "gzip",
		Headers: http.Header{"Authorization": {"Bearer secret"}},
		TLS:     realtime.TLSSnapshot{ServerName: "claude.example", CABundle: []byte("ca")},
	}))
	codex := snapshotWithDestination(t, SignalLogs, mustDestination(t, DestinationConfig{
		Protocol: "grpc", Endpoint: "https://codex.example:4317",
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip",
		Metadata: map[string][]string{"authorization": {"Bearer grpc-secret"}},
		TLS:      realtime.TLSSnapshot{ClientCert: []byte("cert"), ClientKey: []byte("key")},
	}))
	snapshot, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: claude, overlay.Codex: codex,
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := MarshalOriginalExporterSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := UnmarshalOriginalExporterSnapshot(encoded)
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshotCodecDestinations(t, restored)
}

func TestOriginalExporterSnapshotCodecRejectsMalformedCatalogEntries(t *testing.T) {
	validDestination := `{"signal":"logs","protocol":"http","endpoint":"https://example/v1/logs","tls":{}}`
	for _, encoded := range []string{
		`{"version":2,"sourceAware":false,"destinations":[]}`,
		`{"version":1,"sourceAware":false,"destinations":[],"unknown":true}`,
		`{"version":1,"sourceAware":false,"destinations":[` + validDestination + `,` + validDestination + `]}`,
		`{"version":1,"sourceAware":true,"destinations":[` + validDestination + `]}`,
		`{"version":1,"sourceAware":false,"destinations":[]} trailing`,
	} {
		if _, err := UnmarshalOriginalExporterSnapshot([]byte(encoded)); err == nil {
			t.Fatalf("malformed catalog entry accepted: %s", encoded)
		}
	}
}

func TestOriginalExporterSnapshotCodecAcceptsSixDestinationsAtTLSLimit(t *testing.T) {
	material := bytes.Repeat([]byte("A"), maxExporterTLSMaterialBytes)
	destinations := make(map[sourceSignalKey]Destination, maxExporterDestinations)
	for _, source := range []overlay.Source{overlay.Claude, overlay.Codex} {
		for _, signal := range []Signal{SignalLogs, SignalTraces, SignalMetrics} {
			destinations[sourceSignalKey{source: source, signal: signal}] = Destination{
				protocol: "http", endpoint: "https://collector.example", hasTLS: true,
				tls: realtime.TLSSnapshot{CABundle: material, ClientCert: material, ClientKey: material},
			}
		}
	}
	encoded, err := MarshalOriginalExporterSnapshot(OriginalExporterSnapshot{sourceDestinations: destinations})
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) <= 4<<20 || len(encoded) > maxExporterSnapshotBytes {
		t.Fatalf("six-destination catalog size = %d", len(encoded))
	}
}

func TestOriginalExporterSnapshotCodecRejectsTLSMaterialOverLimit(t *testing.T) {
	snapshot := OriginalExporterSnapshot{destinations: map[Signal]Destination{
		SignalLogs: {
			protocol: "http", endpoint: "https://collector.example", hasTLS: true,
			tls: realtime.TLSSnapshot{CABundle: make([]byte, maxExporterTLSMaterialBytes+1)},
		},
	}}
	if _, err := MarshalOriginalExporterSnapshot(snapshot); err == nil {
		t.Fatal("oversized TLS material was accepted")
	}
	if _, err := UnmarshalOriginalExporterSnapshot(make([]byte, maxExporterSnapshotBytes+1)); err == nil {
		t.Fatal("oversized catalog entry was accepted")
	}
}

func assertSnapshotCodecDestinations(t *testing.T, snapshot OriginalExporterSnapshot) {
	t.Helper()
	claude, claudeOK := snapshot.DestinationFor(overlay.Claude, SignalLogs)
	codex, codexOK := snapshot.DestinationFor(overlay.Codex, SignalLogs)
	if !claudeOK || !codexOK || claude.Protocol() != "http" || codex.Protocol() != "grpc" {
		t.Fatalf("restored destinations = claude:%#v/%t codex:%#v/%t", claude, claudeOK, codex, codexOK)
	}
	if claude.ContentType() != "application/json" || claude.ContentEncoding() != "gzip" ||
		claude.Headers().Get("Authorization") != "Bearer secret" ||
		!bytes.Equal(claude.TLS().CABundle, []byte("ca")) {
		t.Fatalf("restored HTTP destination = %#v", claude)
	}
	if codex.GRPCCompressor() != "gzip" || codex.Metadata().Get("authorization")[0] != "Bearer grpc-secret" ||
		!bytes.Equal(codex.TLS().ClientCert, []byte("cert")) || !bytes.Equal(codex.TLS().ClientKey, []byte("key")) {
		t.Fatalf("restored gRPC destination = %#v", codex)
	}
}
