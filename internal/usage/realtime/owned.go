package realtime

import "net/http"

// NewOwnedEnvelope detaches every mutable nested value from caller memory.
func NewOwnedEnvelope(envelope CaptureEnvelope) CaptureEnvelope {
	envelope.Attributes = cloneStringMap(envelope.Attributes)
	envelope.Headers = cloneHeader(envelope.Headers)
	envelope.Payload = cloneBytes(envelope.Payload)
	envelope.Records = cloneSemanticRecords(envelope.Records)
	return envelope
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func cloneHeader(source http.Header) http.Header {
	if source == nil {
		return nil
	}
	result := make(http.Header, len(source))
	for key, values := range source {
		result[key] = cloneStrings(values)
	}
	return result
}

func cloneBytes(source []byte) []byte {
	if source == nil {
		return nil
	}
	result := make([]byte, len(source))
	copy(result, source)
	return result
}

func cloneStrings(source []string) []string {
	if source == nil {
		return nil
	}
	result := make([]string, len(source))
	copy(result, source)
	return result
}

func cloneSemanticRecords(source []SemanticRecord) []SemanticRecord {
	if source == nil {
		return nil
	}
	result := make([]SemanticRecord, len(source))
	copy(result, source)
	for index := range result {
		result[index].Attributes = cloneStringMap(source[index].Attributes)
	}
	return result
}
