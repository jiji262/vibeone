package pricing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// PublishInput supplies offline catalog bytes and a release signing key.
type PublishInput struct {
	CatalogBytes []byte
	KeyID        string
	PrivateKey   ed25519.PrivateKey
	OutputDir    string
}

// PublishResult identifies both release assets and their GitHub digest values.
type PublishResult struct {
	CatalogPath     string `json:"catalogPath"`
	SignaturePath   string `json:"signaturePath"`
	CatalogDigest   string `json:"catalogDigest"`
	SignatureDigest string `json:"signatureDigest"`
}

type publicationAssets struct {
	catalog, signature             []byte
	catalogDigest, signatureDigest string
}

// PublishAssets creates signed release assets entirely offline.
func PublishAssets(input PublishInput) (PublishResult, error) {
	return publishAssets(input, embeddedTrustedKeys())
}

func publishAssets(input PublishInput, trustedKeys map[string]ed25519.PublicKey) (PublishResult, error) {
	if strings.TrimSpace(input.OutputDir) == "" {
		return PublishResult{}, fmt.Errorf("publisher output directory is required")
	}
	assets, err := buildPublication(input, trustedKeys)
	if err != nil {
		return PublishResult{}, err
	}
	return publishGeneration(input.OutputDir, assets, writeCatalogAtomic)
}

func buildPublication(input PublishInput, trustedKeys map[string]ed25519.PublicKey) (publicationAssets, error) {
	if len(input.CatalogBytes) > maxCatalogBytes {
		return publicationAssets{}, fmt.Errorf("price catalog exceeds %d bytes", maxCatalogBytes)
	}
	if _, err := ParseCatalog(input.CatalogBytes); err != nil {
		return publicationAssets{}, err
	}
	if err := validatePublisherKey(input, trustedKeys); err != nil {
		return publicationAssets{}, err
	}
	signature := ed25519.Sign(input.PrivateKey, input.CatalogBytes)
	envelope, err := json.Marshal(signatureEnvelope{
		KeyID: input.KeyID, SignatureBase64: base64.StdEncoding.EncodeToString(signature),
	})
	if err != nil {
		return publicationAssets{}, fmt.Errorf("encode catalog signature: %w", err)
	}
	return publicationAssets{
		catalog: input.CatalogBytes, signature: envelope,
		catalogDigest: digestString(input.CatalogBytes), signatureDigest: digestString(envelope),
	}, nil
}

func validatePublisherKey(input PublishInput, trustedKeys map[string]ed25519.PublicKey) error {
	trusted, found := trustedKeys[input.KeyID]
	if !found || len(trusted) != ed25519.PublicKeySize {
		return fmt.Errorf("publisher key ID %q is not embedded trust", input.KeyID)
	}
	if len(input.PrivateKey) != ed25519.PrivateKeySize {
		return fmt.Errorf("invalid Ed25519 private key")
	}
	publicKey := input.PrivateKey.Public().(ed25519.PublicKey)
	if !bytes.Equal(publicKey, trusted) {
		return fmt.Errorf("publisher private key does not match embedded public key %q", input.KeyID)
	}
	return nil
}

func digestString(payload []byte) string {
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}
