package pricing

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

const (
	maxCommunityMetaBytes = 64 << 10
	maxCommunityETagBytes = 256
)

// communityMeta 是社区价格表副本的元数据;SHA256 为空表示还没有下载的好副本。
type communityMeta struct {
	ETag          string    `json:"etag,omitempty"`
	LastAttemptAt time.Time `json:"lastAttemptAt"`
	LastSuccessAt time.Time `json:"lastSuccessAt"`
	SHA256        string    `json:"sha256,omitempty"`
	Entries       int       `json:"entries"`
}

func decodeCommunityMeta(payload []byte) (communityMeta, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var meta communityMeta
	if err := decoder.Decode(&meta); err != nil {
		return communityMeta{}, fmt.Errorf("decode community price meta: %w", err)
	}
	if meta.Entries < 0 || !validCommunityETag(meta.ETag) || !validSHA256Hex(meta.SHA256) {
		return communityMeta{}, fmt.Errorf("community price meta is invalid")
	}
	return meta, nil
}

// validCommunityETag 只收可打印 ASCII,避免把上游的怪值原样写回请求头。
func validCommunityETag(value string) bool {
	if len(value) > maxCommunityETagBytes {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < ' ' || value[index] > '~' {
			return false
		}
	}
	return true
}

func validSHA256Hex(value string) bool {
	if value == "" {
		return true
	}
	if len(value) != sha256.Size*2 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
