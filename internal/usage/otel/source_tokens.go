package otel

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"

	"cursor/internal/usage/overlay"
)

const sourceTokenDomain = "cursorhub-usage-source-v1\x00"

// DeriveSourceTokens creates stable source-specific wire credentials from the
// owner-only 32-byte master token. The master itself is never sent by overlays.
func DeriveSourceTokens(master string) (map[overlay.Source]string, error) {
	key, err := base64.RawURLEncoding.DecodeString(master)
	if err != nil || len(key) != localTokenBytes || base64.RawURLEncoding.EncodeToString(key) != master {
		return nil, errors.New("OTLP master token must encode exactly 32 bytes")
	}
	return map[overlay.Source]string{
		overlay.Claude: deriveSourceToken(key, overlay.Claude),
		overlay.Codex:  deriveSourceToken(key, overlay.Codex),
	}, nil
}

func deriveSourceToken(key []byte, source overlay.Source) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(sourceTokenDomain + string(source)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
