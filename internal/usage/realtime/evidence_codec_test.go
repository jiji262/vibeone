package realtime

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"testing"

	"cursor/internal/usage"
)

func TestEvidenceArtifactCodecPreservesHeadersAndBodyExactly(t *testing.T) {
	evidence := Evidence{
		ContentType: "application/x-protobuf", ContentEncoding: "gzip",
		CanonicalHeaders: CanonicalHeaderBytes(http.Header{"X-Z": {"last"}, "x-a": {"first", "second"}}),
		Body:             []byte{0, 1, 2, 255},
	}
	encoded, err := EncodeEvidence(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(encoded, []byte{'V', 'B', 'U', 'E', 0, 1}) {
		t.Fatalf("evidence magic = %x", encoded[:min(len(encoded), 6)])
	}
	metadataLength := int(binary.BigEndian.Uint32(encoded[6:10]))
	if got := binary.BigEndian.Uint64(encoded[10:18]); got != uint64(len(evidence.Body)) {
		t.Fatalf("evidence body length = %d, want %d", got, len(evidence.Body))
	}
	wantMetadata := []byte(`{"contentType":"application/x-protobuf","contentEncoding":"gzip","headers":[{"name":"x-a","values":["first","second"]},{"name":"x-z","values":["last"]}]}`)
	if !bytes.Equal(encoded[18:18+metadataLength], wantMetadata) {
		t.Fatalf("metadata = %s, want %s", encoded[18:18+metadataLength], wantMetadata)
	}
	if !bytes.Equal(encoded[18+metadataLength:], evidence.Body) {
		t.Fatal("wire body is not byte-exact")
	}
	decoded, err := DecodeEvidence(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ContentType != evidence.ContentType || decoded.ContentEncoding != evidence.ContentEncoding {
		t.Fatalf("decoded metadata = %#v", decoded)
	}
	if !bytes.Equal(decoded.CanonicalHeaders, evidence.CanonicalHeaders) || !bytes.Equal(decoded.Body, evidence.Body) {
		t.Fatalf("decoded evidence changed bytes: %#v", decoded)
	}
	again, err := EncodeEvidence(evidence)
	if err != nil || !bytes.Equal(encoded, again) {
		t.Fatal("evidence encoding is not deterministic")
	}
}

func TestEvidenceArtifactCodecRejectsMalformedContainer(t *testing.T) {
	valid := `{"contentType":"text/plain","contentEncoding":"","headers":[]}`
	tests := map[string][]byte{
		"bad magic":           []byte("bad"),
		"missing body length": append([]byte{'V', 'B', 'U', 'E', 0, 1, 0, 0, 0, 0}, []byte(valid)...),
		"short metadata":      evidenceWire(99, 0, []byte(valid)),
		"short body":          evidenceWire(uint32(len(valid)), 2, []byte(valid+"x")),
		"trailing body":       evidenceWire(uint32(len(valid)), 0, []byte(valid+"x")),
		"body overflow":       evidenceWire(uint32(len(valid)), ^uint64(0), []byte(valid)),
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeEvidence(content); err == nil {
				t.Fatalf("accepted malformed evidence %x", content)
			}
		})
	}
	if usage.EvidenceMediaType != "application/vnd.vibeone.usage-evidence.v1" {
		t.Fatalf("evidence media type = %q", usage.EvidenceMediaType)
	}
}

func TestEvidenceArtifactCodecRejectsNonCanonicalMetadata(t *testing.T) {
	tests := map[string]string{
		"unknown field":        `{"contentType":"text/plain","contentEncoding":"","headers":[],"extra":true}`,
		"duplicate field":      `{"contentType":"text/plain","contentType":"text/html","contentEncoding":"","headers":[]}`,
		"nested duplicate":     `{"contentType":"text/plain","contentEncoding":"","headers":[{"name":"x-a","name":"x-b","values":[]}]}`,
		"nested unknown":       `{"contentType":"text/plain","contentEncoding":"","headers":[{"name":"x-a","values":[],"extra":true}]}`,
		"null headers":         `{"contentType":"text/plain","contentEncoding":"","headers":null}`,
		"null header values":   `{"contentType":"text/plain","contentEncoding":"","headers":[{"name":"x-a","values":null}]}`,
		"noncanonical order":   `{"headers":[],"contentType":"text/plain","contentEncoding":""}`,
		"noncanonical spacing": `{"contentType": "text/plain","contentEncoding":"","headers":[]}`,
		"trailing JSON":        `{"contentType":"text/plain","contentEncoding":"","headers":[]}null`,
	}
	for name, metadata := range tests {
		t.Run(name, func(t *testing.T) {
			content := evidenceWire(uint32(len(metadata)), 0, []byte(metadata))
			if _, err := DecodeEvidence(content); err == nil {
				t.Fatalf("accepted metadata %s", metadata)
			}
		})
	}
}

func TestEvidenceArtifactCodecRejectsNonCanonicalHeaderInput(t *testing.T) {
	for _, headers := range [][]byte{
		[]byte("null"),
		[]byte(`[{"name":"x-a","values":null}]`),
	} {
		if _, err := EncodeEvidence(Evidence{CanonicalHeaders: headers}); err == nil {
			t.Fatalf("accepted noncanonical headers %s", headers)
		}
	}
}

func TestCanonicalHeaderBytesNormalizesNilValues(t *testing.T) {
	got := CanonicalHeaderBytes(http.Header{"X-Empty": nil})
	want := []byte(`[{"name":"x-empty","values":[]}]`)
	if !bytes.Equal(got, want) {
		t.Fatalf("canonical empty header = %s, want %s", got, want)
	}
	if _, err := EncodeEvidence(Evidence{CanonicalHeaders: got}); err != nil {
		t.Fatalf("normalized empty header rejected: %v", err)
	}
}

func evidenceWire(metadataLength uint32, bodyLength uint64, suffix []byte) []byte {
	content := make([]byte, 18+len(suffix))
	copy(content, []byte{'C', 'H', 'U', 'E', 0, 1})
	binary.BigEndian.PutUint32(content[6:10], metadataLength)
	binary.BigEndian.PutUint64(content[10:18], bodyLength)
	copy(content[18:], suffix)
	return content
}
