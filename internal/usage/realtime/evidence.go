package realtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"cursor/internal/usage"
)

const (
	EvidenceMediaType  = "application/vnd.cursorhub.usage-evidence.v1"
	evidencePrefixSize = len(evidenceMagic) + 4 + 8
)

var evidenceMagic = [6]byte{'C', 'H', 'U', 'E', 0, 1}

// Evidence is byte-exact body data plus a deterministic header representation.
type Evidence struct {
	EnvelopeID       string
	SourceID         string
	ContentType      string
	ContentEncoding  string
	CapturedAt       time.Time
	Body             []byte
	CanonicalHeaders []byte
}

// EvidenceStore writes evidence to durable CAS before fact ingestion.
type EvidenceStore interface {
	PutEvidence(context.Context, Evidence) (usage.Artifact, error)
}

type canonicalHeader struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type evidenceMetadata struct {
	ContentType     string            `json:"contentType"`
	ContentEncoding string            `json:"contentEncoding"`
	Headers         []canonicalHeader `json:"headers"`
}

// EncodeEvidence packs canonical transport metadata and the exact entity body.
func EncodeEvidence(evidence Evidence) ([]byte, error) {
	headers, err := decodeCanonicalHeaders(evidence.CanonicalHeaders)
	if err != nil {
		return nil, err
	}
	metadata := evidenceMetadata{evidence.ContentType, evidence.ContentEncoding, headers}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	if uint64(len(encoded)) > math.MaxUint32 {
		return nil, fmt.Errorf("evidence metadata exceeds uint32 length")
	}
	if len(encoded) > maxInt()-evidencePrefixSize-len(evidence.Body) {
		return nil, fmt.Errorf("evidence container length overflows int")
	}
	result := make([]byte, evidencePrefixSize+len(encoded)+len(evidence.Body))
	copy(result, evidenceMagic[:])
	binary.BigEndian.PutUint32(result[6:10], uint32(len(encoded)))
	binary.BigEndian.PutUint64(result[10:18], uint64(len(evidence.Body)))
	copy(result[evidencePrefixSize:], encoded)
	copy(result[evidencePrefixSize+len(encoded):], evidence.Body)
	return result, nil
}

// DecodeEvidence validates the v1 container and returns owned byte slices.
func DecodeEvidence(content []byte) (Evidence, error) {
	if len(content) < evidencePrefixSize || !bytes.Equal(content[:len(evidenceMagic)], evidenceMagic[:]) {
		return Evidence{}, fmt.Errorf("invalid evidence container magic")
	}
	metadataSize := uint64(binary.BigEndian.Uint32(content[6:10]))
	bodySize := binary.BigEndian.Uint64(content[10:18])
	if metadataSize > uint64(len(content)-evidencePrefixSize) {
		return Evidence{}, io.ErrUnexpectedEOF
	}
	metadataEnd := evidencePrefixSize + int(metadataSize)
	if bodySize != uint64(len(content)-metadataEnd) {
		return Evidence{}, fmt.Errorf("evidence body length mismatch")
	}
	metadataBytes := content[evidencePrefixSize:metadataEnd]
	metadata, err := decodeEvidenceMetadata(metadataBytes)
	if err != nil {
		return Evidence{}, err
	}
	headers, _ := json.Marshal(metadata.Headers)
	return Evidence{ContentType: metadata.ContentType, ContentEncoding: metadata.ContentEncoding,
		CanonicalHeaders: headers, Body: cloneBytes(content[metadataEnd:])}, nil
}

func decodeEvidenceMetadata(content []byte) (evidenceMetadata, error) {
	var metadata evidenceMetadata
	if err := decodeStrictJSON(content, &metadata); err != nil {
		return evidenceMetadata{}, fmt.Errorf("decode evidence metadata: %w", err)
	}
	canonical, err := json.Marshal(metadata)
	if err != nil || !bytes.Equal(canonical, content) || !validCanonicalHeaders(metadata.Headers) {
		return evidenceMetadata{}, fmt.Errorf("evidence metadata is not canonical")
	}
	return metadata, nil
}

func decodeCanonicalHeaders(content []byte) ([]canonicalHeader, error) {
	if len(content) == 0 {
		return []canonicalHeader{}, nil
	}
	var headers []canonicalHeader
	if err := decodeStrictJSON(content, &headers); err != nil || !validCanonicalHeaders(headers) {
		return nil, fmt.Errorf("invalid canonical evidence headers")
	}
	canonical, _ := json.Marshal(headers)
	if !bytes.Equal(canonical, content) {
		return nil, fmt.Errorf("evidence headers are not canonical JSON")
	}
	return headers, nil
}

func decodeStrictJSON(content []byte, target any) error {
	if err := rejectDuplicateJSONFields(content); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return ensureJSONEOF(decoder)
}

func rejectDuplicateJSONFields(content []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := consumeJSONValue(decoder); err != nil {
		return err
	}
	return ensureJSONEOF(decoder)
}

func consumeJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	seen := make(map[string]struct{})
	for decoder.More() {
		if delimiter == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return fmt.Errorf("evidence metadata object key is not a string")
			}
			if _, duplicate := seen[name]; duplicate {
				return fmt.Errorf("duplicate evidence metadata field %q", name)
			}
			seen[name] = struct{}{}
		}
		if err := consumeJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func validCanonicalHeaders(headers []canonicalHeader) bool {
	if headers == nil {
		return false
	}
	for index, header := range headers {
		if header.Name == "" || header.Name != strings.ToLower(header.Name) || header.Values == nil {
			return false
		}
		if index != 0 && headers[index-1].Name >= header.Name {
			return false
		}
	}
	return true
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("evidence metadata has trailing JSON")
	}
	return nil
}

func maxInt() int { return int(^uint(0) >> 1) }

// CanonicalHeaderBytes returns stable JSON independent of Go map iteration.
func CanonicalHeaderBytes(headers http.Header) []byte {
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := strings.ToLower(keys[i]), strings.ToLower(keys[j])
		if left == right {
			return keys[i] < keys[j]
		}
		return left < right
	})
	grouped := make([]canonicalHeader, 0, len(keys))
	for _, key := range keys {
		name := strings.ToLower(key)
		last := len(grouped) - 1
		if last < 0 || grouped[last].Name != name {
			grouped = append(grouped, canonicalHeader{Name: name, Values: []string{}})
			last++
		}
		grouped[last].Values = append(grouped[last].Values, headers[key]...)
	}
	encoded, _ := json.Marshal(grouped)
	return encoded
}
