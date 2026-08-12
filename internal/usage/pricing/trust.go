package pricing

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

const (
	currentSigningKeyID = "cursorhub-pricing-2026-current"
	nextSigningKeyID    = "cursorhub-pricing-2026-next"
)

var embeddedSigningKeys = map[string]string{
	currentSigningKeyID: "hgnc7dnOO2e8H7ht/jRNIxY22AhKD2eUpChOVoRHsBU=",
	nextSigningKeyID:    "ZQeRNXrTd80as6znMYs4Xh1GmpRh3Iz0hQOyqShShec=",
}

type signatureEnvelope struct {
	KeyID           string `json:"key_id"`
	SignatureBase64 string `json:"signature_base64"`
}

func embeddedTrustedKeys() map[string]ed25519.PublicKey {
	keys := make(map[string]ed25519.PublicKey, len(embeddedSigningKeys))
	for keyID, encoded := range embeddedSigningKeys {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(decoded) == ed25519.PublicKeySize {
			keys[keyID] = ed25519.PublicKey(decoded)
		}
	}
	return keys
}

func verifyCatalogSignature(payload, envelopeJSON []byte, keys map[string]ed25519.PublicKey) error {
	if err := rejectDuplicateJSONKeys(envelopeJSON); err != nil {
		return fmt.Errorf("invalid signature envelope: %w", err)
	}
	if _, err := exactJSONObject(envelopeJSON, signatureJSONFields); err != nil {
		return fmt.Errorf("invalid signature envelope: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(envelopeJSON))
	decoder.DisallowUnknownFields()
	var envelope signatureEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return fmt.Errorf("decode signature envelope: %w", err)
	}
	if err := ensureJSONEnd(decoder); err != nil {
		return fmt.Errorf("decode signature envelope: %w", err)
	}
	publicKey, found := keys[envelope.KeyID]
	if !found || len(publicKey) != ed25519.PublicKeySize {
		return fmt.Errorf("untrusted price catalog signing key %q", envelope.KeyID)
	}
	signature, err := base64.StdEncoding.DecodeString(envelope.SignatureBase64)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return fmt.Errorf("invalid Ed25519 signature encoding")
	}
	if !ed25519.Verify(publicKey, payload, signature) {
		return fmt.Errorf("price catalog Ed25519 signature verification failed")
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value")
		}
		return err
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	switch delimiter {
	case '{':
		return scanJSONObject(decoder)
	case '[':
		return scanJSONArray(decoder)
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
}

func scanJSONObject(decoder *json.Decoder) error {
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return fmt.Errorf("duplicate or invalid JSON key %q", key)
		}
		seen[key] = true
		if err := scanJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func scanJSONArray(decoder *json.Decoder) error {
	for decoder.More() {
		if err := scanJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}
