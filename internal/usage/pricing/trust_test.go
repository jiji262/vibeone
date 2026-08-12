package pricing

import (
	"bytes"
	"crypto/ed25519"
	"testing"
)

func TestSignatureEnvelopeRejectsCaseVariantSchemaFields(t *testing.T) {
	payload := []byte("catalog")
	envelope := signedEnvelopeBytes(payload, testKeyID, testPrivateKey)
	envelope = bytes.Replace(envelope, []byte(`"key_id"`), []byte(`"Key_ID"`), 1)
	keys := map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)}
	if err := verifyCatalogSignature(payload, envelope, keys); err == nil {
		t.Fatal("case-variant signature field was accepted")
	}
}
