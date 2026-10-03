package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cursor/internal/usage/pricing"
)

func TestRunPublishesExactSignedAssetPair(t *testing.T) {
	catalogPath := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(catalogPath, []byte(`{"version":"fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	privateKey := ed25519.NewKeyFromSeed([]byte("0123456789abcdef0123456789abcdef"))
	environment := map[string]string{
		signingKeyIDEnv:      "test-key",
		signingPrivateKeyEnv: base64.StdEncoding.EncodeToString(privateKey),
	}
	called := false
	output := new(bytes.Buffer)
	err := run([]string{"--catalog", catalogPath}, commandDeps{
		getenv: func(key string) string { return environment[key] }, stdout: output,
		publish: func(input pricing.PublishInput) (pricing.PublishResult, error) {
			called = true
			if input.KeyID != "test-key" || !bytes.Equal(input.PrivateKey, privateKey) {
				t.Fatalf("publisher input = %#v", input)
			}
			return pricing.PublishResult{
				CatalogPath:   filepath.Join(input.OutputDir, pricing.CatalogAssetName),
				SignaturePath: filepath.Join(input.OutputDir, pricing.SignatureAssetName),
			}, nil
		},
	})
	if err != nil || !called || !strings.Contains(output.String(), pricing.SignatureAssetName) {
		t.Fatalf("run output = %q, called=%v, err=%v", output, called, err)
	}
}

func TestRunRejectsCatalogOverTwoMiBBeforePublisher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, make([]byte, maxCatalogBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	err := run([]string{"--catalog", path}, commandDeps{
		getenv: func(string) string { return "unused" }, stdout: new(bytes.Buffer),
		publish: func(pricing.PublishInput) (pricing.PublishResult, error) {
			called = true
			return pricing.PublishResult{}, nil
		},
	})
	if err == nil || called {
		t.Fatalf("oversized catalog err=%v publisherCalled=%v", err, called)
	}
}

func TestWorkflowRequiresExistingReleaseAndUploadsTheSignedAssetPair(t *testing.T) {
	workflow := readRepositoryFile(t, ".github/workflows/release-usage-catalog.yml")
	assertWorkflowRejectsMutableActions(t, workflow)
	assertWorkflowUsesLatestExistingRelease(t, workflow)
	assertWorkflowUploadsExactAssets(t, workflow)
	assertWorkflowSeparatesCredentials(t, workflow)
}

func assertWorkflowRejectsMutableActions(t *testing.T, workflow string) {
	t.Helper()
	for _, mutableAction := range []string{"actions/checkout@v4", "actions/setup-go@v5"} {
		if strings.Contains(workflow, mutableAction) {
			t.Fatalf("privileged workflow action must be pinned by commit SHA: %s", mutableAction)
		}
	}
}

func assertWorkflowUsesLatestExistingRelease(t *testing.T, workflow string) {
	t.Helper()
	view := `gh release view "$TAG" --repo "$GITHUB_REPOSITORY" >/dev/null`
	upload := `gh release upload "$TAG" --repo "$GITHUB_REPOSITORY"`
	if !strings.Contains(workflow, `LATEST_TAG="$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" --jq .tag_name)"`) {
		t.Fatal("workflow must publish only to the release exposed by /releases/latest")
	}
	if !strings.Contains(workflow, "permissions: { contents: write }") || !strings.Contains(workflow, "workflow_dispatch:") {
		t.Fatalf("workflow permissions/dispatch missing:\n%s", workflow)
	}
	if strings.Index(workflow, view) < 0 || strings.Index(workflow, view) > strings.Index(workflow, upload) {
		t.Fatalf("release existence check must precede upload:\n%s", workflow)
	}
	if strings.Contains(workflow, "gh release create") {
		t.Fatal("catalog workflow must not create application releases")
	}
	if strings.Contains(workflow, `TAG="${{ inputs.tag }}"`) || !strings.Contains(workflow, `^v[0-9]+\.[0-9]+\.[0-9]+$`) {
		t.Fatal("workflow dispatch tag must pass through validated environment data")
	}
}

func assertWorkflowUploadsExactAssets(t *testing.T, workflow string) {
	t.Helper()
	for _, assetName := range []string{pricing.CatalogAssetName, pricing.SignatureAssetName} {
		if !strings.Contains(workflow, "usage-price-catalog-assets/"+assetName+"\n") &&
			!strings.Contains(workflow, "usage-price-catalog-assets/"+assetName+" ") {
			t.Fatalf("workflow does not upload %q:\n%s", assetName, workflow)
		}
	}
}

func assertWorkflowSeparatesCredentials(t *testing.T, workflow string) {
	t.Helper()
	if strings.Count(workflow, "VIBEONE_USAGE_PRICE_SIGNING_KEY_PEM_BASE64:") != 1 || strings.Count(workflow, "GH_TOKEN:") != 2 {
		t.Fatal("signing and GitHub credentials must remain in separate steps")
	}
	if !strings.Contains(workflow, "environment: usage-price-catalog-signing") ||
		!strings.Contains(workflow, "github.ref == 'refs/heads/main'") {
		t.Fatal("signing job must require protected environment approval and trusted main ref")
	}
}

func TestWorkflowUsesImmutableTrustedTagAndKeepsSigningKeyOutOfRepositoryCode(t *testing.T) {
	workflow := readRepositoryFile(t, ".github/workflows/release-usage-catalog.yml")
	assertWorkflowActionsArePinned(t, workflow)
	for _, required := range []string{
		`github.repository == 'jiji262/vibeone'`,
		`github.ref == 'refs/heads/main'`,
		`github.ref_protected`,
		`^v[0-9]+\.[0-9]+\.[0-9]+$`,
		`git show-ref --verify --quiet "refs/tags/$TAG"`,
		`git merge-base --is-ancestor "$TAG" "origin/main"`,
		`git checkout --detach "refs/tags/$TAG"`,
		`fetch-depth: 0`,
		`VIBEONE_USAGE_PRICE_SIGNING_KEY_PEM_BASE64`,
		`openssl pkeyutl -sign -rawin`,
		`openssl pkeyutl -verify -rawin -pubin -keyform DER`,
	} {
		if !strings.Contains(workflow, required) {
			t.Fatalf("workflow missing immutable release safeguard %q", required)
		}
	}
	if strings.Contains(workflow, "go run ./scripts/release-usage-catalog") {
		t.Fatal("workflow must not pass signing-key secrets to repository Go code")
	}
	const rawSecret = "VIBEONE_USAGE_PRICE_SIGNING_KEY_BASE64"
	if strings.Contains(workflow, rawSecret) {
		t.Fatalf("workflow must not use the raw private-key secret %q consumed by repository code", rawSecret)
	}
}

func assertWorkflowActionsArePinned(t *testing.T, workflow string) {
	t.Helper()
	uses := regexp.MustCompile(`(?m)^\s*-\s+uses:\s+([^\s]+)`).FindAllStringSubmatch(workflow, -1)
	if len(uses) == 0 {
		t.Fatal("workflow must pin each action used by the signing job")
	}
	pinned := regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)
	for _, action := range uses {
		if !pinned.MatchString(action[1]) {
			t.Fatalf("workflow action is not pinned to a 40-character commit SHA: %s", action[1])
		}
	}
}

func TestReleaseRunbookDocumentsManualOnlyDigestVerification(t *testing.T) {
	runbook := readRepositoryFile(t, "docs/release/usage-price-catalog.md")
	for _, required := range []string{
		"手动", "sha256:", "required reviewers", pricing.CatalogAssetName, pricing.SignatureAssetName,
		"USAGE_PRICE_SIGNING_KEY_PEM_BASE64", "PKCS#8 PEM", "vX.Y.Z",
	} {
		if !strings.Contains(runbook, required) {
			t.Fatalf("runbook missing %q", required)
		}
	}
}

func readRepositoryFile(t *testing.T, relative string) string {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("..", "..", relative))
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}
