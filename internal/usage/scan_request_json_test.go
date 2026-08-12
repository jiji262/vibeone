package usage

import (
	"encoding/json"
	"strings"
	"testing"
)

// ScanRequest.UnmarshalJSON requires sourceIDs to be present, but several
// producers copy the slice with append([]string(nil), ...), which yields nil
// for an all-sources scan. That marshalled to "sourceIDs":null, and decoding
// null into *[]string sets the pointer back to nil, so every "扫描全部来源"
// response failed with "scan request requires sourceIDs and mode".
func TestScanRequestEncodesEmptySourcesAsArrayNotNull(t *testing.T) {
	for _, request := range []ScanRequest{
		{SourceIDs: nil, Mode: ScanModeScan},
		{SourceIDs: []string{}, Mode: ScanModeScan},
	} {
		encoded, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "null") {
			t.Fatalf("ScanRequest encoded as %s, want an explicit array", encoded)
		}
		var decoded ScanRequest
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("round trip of %s failed: %v", encoded, err)
		}
		if decoded.Mode != ScanModeScan || len(decoded.SourceIDs) != 0 {
			t.Fatalf("round trip = %#v", decoded)
		}
	}
}

func TestScanRequestRoundTripsInsideAnEnvelope(t *testing.T) {
	type envelope struct {
		Request ScanRequest `json:"request"`
	}
	encoded, err := json.Marshal(envelope{Request: ScanRequest{Mode: ScanModeRebuildIndex}})
	if err != nil {
		t.Fatal(err)
	}
	var decoded envelope
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("envelope round trip of %s failed: %v", encoded, err)
	}
	if decoded.Request.Mode != ScanModeRebuildIndex {
		t.Fatalf("envelope round trip = %#v", decoded.Request)
	}
}

func TestScanRequestStillRejectsMissingFields(t *testing.T) {
	var decoded ScanRequest
	if err := json.Unmarshal([]byte(`{"mode":"scan"}`), &decoded); err == nil {
		t.Fatal("decoding a request without sourceIDs succeeded, want a refusal")
	}
	if err := json.Unmarshal([]byte(`{"sourceIDs":[]}`), &decoded); err == nil {
		t.Fatal("decoding a request without mode succeeded, want a refusal")
	}
}
