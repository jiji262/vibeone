package client

import (
	"encoding/json"
	"os"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

type requestHashGoldenFile struct {
	Cases []struct {
		Name    string                          `json:"name"`
		Adapter serverconfig.ModelAdapterConfig `json:"adapter"`
		Hash    string                          `json:"hash"`
	} `json:"cases"`
}

// TestRequestHashMatchesFrontendGolden 钉住前后端测速哈希一致:
// 前端 frontend/tests/requestHashGolden.test.mjs 读同一份夹具,任一端增删字段都会让其中一边变红。
func TestRequestHashMatchesFrontendGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/request_hash_golden.json")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	var golden requestHashGoldenFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	for _, testCase := range golden.Cases {
		if got := buildModelAdapterTestRequestHash(testCase.Adapter); got != testCase.Hash {
			t.Errorf("%s: hash = %s, want %s", testCase.Name, got, testCase.Hash)
		}
	}
}
