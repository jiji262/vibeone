package otel

import (
	"bytes"
	"net/http"
	"testing"
)

func TestLimitHTTPWireBoundaryAndPlusOne(t *testing.T) {
	boundary := paddedJSON(MaxHTTPWireBytes)
	assertHTTPPayloadStatus(t, httpLimitCase{boundary, "", http.StatusOK, 1})
	assertHTTPPayloadStatus(t, httpLimitCase{paddedJSON(MaxHTTPWireBytes + 1), "", http.StatusRequestEntityTooLarge, 0})
}

func TestLimitHTTPDecodedBoundaryAndGzipBomb(t *testing.T) {
	boundary := gzipBytes(t, paddedJSON(MaxHTTPDecodedBytes))
	assertHTTPPayloadStatus(t, httpLimitCase{boundary, "gzip", http.StatusOK, 1})
	bomb := gzipBytes(t, paddedJSON(MaxHTTPDecodedBytes+1))
	assertHTTPPayloadStatus(t, httpLimitCase{bomb, "gzip", http.StatusRequestEntityTooLarge, 0})
}

type httpLimitCase struct {
	payload                   []byte
	encoding                  string
	wantStatus, wantEnvelopes int
}

func assertHTTPPayloadStatus(t *testing.T, test httpLimitCase) {
	t.Helper()
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	request, err := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(test.payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Content-Encoding", test.encoding)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != test.wantStatus || len(sink.snapshot()) != test.wantEnvelopes {
		t.Fatalf("status/envelopes = %d/%d, want %d/%d", response.StatusCode, len(sink.snapshot()), test.wantStatus, test.wantEnvelopes)
	}
}

func paddedJSON(size int) []byte {
	result := bytes.Repeat([]byte{' '}, size)
	copy(result, []byte("{}"))
	return result
}
