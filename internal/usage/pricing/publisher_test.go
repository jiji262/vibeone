package pricing

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishAssetsProducesTrustedCatalogSignatureAndDigests(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	trusted := map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)}
	outputDir := filepath.Join(t.TempDir(), "generation")
	result, err := publishAssets(PublishInput{
		CatalogBytes: payload, KeyID: testKeyID, PrivateKey: testPrivateKey, OutputDir: outputDir,
	}, trusted)
	if err != nil {
		t.Fatalf("publish assets: %v", err)
	}
	installed, _ := os.ReadFile(result.CatalogPath)
	signature, _ := os.ReadFile(result.SignaturePath)
	if string(installed) != string(payload) {
		t.Fatal("publisher changed raw catalog bytes")
	}
	if result.CatalogDigest != sha256Digest(installed) || result.SignatureDigest != sha256Digest(signature) {
		t.Fatalf("publisher digests = %#v", result)
	}
	if err := verifyCatalogSignature(installed, signature, trusted); err != nil {
		t.Fatalf("published signature is not trusted: %v", err)
	}
	if filepath.Base(result.CatalogPath) != CatalogAssetName || filepath.Base(result.SignaturePath) != SignatureAssetName {
		t.Fatalf("publisher filenames = %#v", result)
	}
	if filepath.Dir(result.CatalogPath) != outputDir || filepath.Dir(result.SignaturePath) != outputDir {
		t.Fatalf("assets were not published as one generation: %#v", result)
	}
}

func TestPublishAssetsRequiresPrivateKeyMatchingEmbeddedTrust(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	_, err := PublishAssets(PublishInput{
		CatalogBytes: payload, KeyID: currentSigningKeyID,
		PrivateKey: testPrivateKey, OutputDir: t.TempDir(),
	})
	if err == nil {
		t.Fatal("publisher accepted a private key unrelated to embedded public trust")
	}
}

func TestPublishAssetsEnforcesCatalogSizeBeforeSigning(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	trusted := map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)}
	publish := func(size int) error {
		_, err := publishAssets(PublishInput{
			CatalogBytes: paddedCatalog(t, payload, size), KeyID: testKeyID,
			PrivateKey: testPrivateKey, OutputDir: filepath.Join(t.TempDir(), "generation"),
		}, trusted)
		return err
	}
	if err := publish(maxCatalogBytes); err != nil {
		t.Fatalf("2 MiB boundary rejected: %v", err)
	}
	if err := publish(maxCatalogBytes + 1); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("2 MiB + 1 result = %v", err)
	}
}

func paddedCatalog(t *testing.T, payload []byte, size int) []byte {
	t.Helper()
	if len(payload) > size {
		t.Fatalf("catalog fixture length %d exceeds requested %d", len(payload), size)
	}
	return append(append([]byte(nil), payload...), bytes.Repeat([]byte(" "), size-len(payload))...)
}

func TestPublishGenerationFailureKeepsPreviousAssets(t *testing.T) {
	outputDir := t.TempDir()
	oldCatalog := filepath.Join(outputDir, CatalogAssetName)
	oldSignature := filepath.Join(outputDir, SignatureAssetName)
	if err := os.WriteFile(oldCatalog, []byte("old-catalog"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldSignature, []byte("old-signature"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err := publishGeneration(outputDir, publicationAssets{}, func(path string, payload []byte) error {
		calls++
		if calls == 2 {
			return errors.New("signature write failed")
		}
		return writeCatalogAtomic(path, payload)
	})
	if err == nil {
		t.Fatal("partial publication succeeded")
	}
	assertFileContent(t, oldCatalog, "old-catalog")
	assertFileContent(t, oldSignature, "old-signature")
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	payload, err := os.ReadFile(path)
	if err != nil || string(payload) != want {
		t.Fatalf("%s = %q, %v", path, payload, err)
	}
}
