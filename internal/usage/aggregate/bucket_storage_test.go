package aggregate

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// 支持旧库的完整对象，同时保留「已知为零」与「未知」的区别。
func TestCompactCoverageKeepsKnownZero(t *testing.T) {
	const legacy = `{"TokenUsage":{"InputNonCached":0,"InputCacheRead":null},"TokenCoverage":{"InputNonCached":{"KnownFacts":1,"UnknownFacts":0,"RejectedFacts":0,"Overflowed":false},"InputCacheRead":{"KnownFacts":0,"UnknownFacts":1,"RejectedFacts":0,"Overflowed":false}}}`
	var original, decoded Bucket
	if err := json.Unmarshal([]byte(legacy), &original); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"Overflowed":false`)) || bytes.Contains(data, []byte(`"InputCacheRead":null`)) {
		t.Fatal("stored default values")
	}
	if err := json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(original, decoded) {
		t.Fatalf("lossy bucket round trip: %s, %v", data, err)
	}
}
