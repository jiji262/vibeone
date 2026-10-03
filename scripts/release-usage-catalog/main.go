package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"cursor/internal/usage/pricing"
)

const (
	signingKeyIDEnv      = "VIBEONE_USAGE_PRICE_SIGNING_KEY_ID"
	signingPrivateKeyEnv = "VIBEONE_USAGE_PRICE_SIGNING_KEY_BASE64"
	defaultOutputDir     = "usage-price-catalog-assets"
	maxCatalogBytes      = 2 << 20
)

func lookupSigningEnv(getenv func(string) string, name string) string {
	return strings.TrimSpace(getenv(name))
}

type commandDeps struct {
	getenv  func(string) string
	stdout  io.Writer
	publish func(pricing.PublishInput) (pricing.PublishResult, error)
}

func main() {
	err := run(os.Args[1:], commandDeps{
		getenv: os.Getenv, stdout: os.Stdout, publish: pricing.PublishAssets,
	})
	if err != nil {
		log.Fatal(err)
	}
}

func run(args []string, deps commandDeps) error {
	flags := flag.NewFlagSet("release-usage-catalog", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	catalogPath := flags.String("catalog", "", "catalog JSON path")
	outputDir := flags.String("output-dir", defaultOutputDir, "atomic asset generation directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*catalogPath) == "" {
		return fmt.Errorf("--catalog is required")
	}
	payload, err := readCatalog(*catalogPath)
	if err != nil {
		return err
	}
	privateKey, err := signingPrivateKey(lookupSigningEnv(deps.getenv, signingPrivateKeyEnv))
	if err != nil {
		return err
	}
	result, err := deps.publish(pricing.PublishInput{
		CatalogBytes: payload, KeyID: lookupSigningEnv(deps.getenv, signingKeyIDEnv),
		PrivateKey: privateKey, OutputDir: *outputDir,
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(deps.stdout, "%s\n%s\n", result.CatalogPath, result.SignaturePath)
	return err
}

func readCatalog(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open catalog: %w", err)
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, maxCatalogBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read catalog: %w", err)
	}
	if len(payload) > maxCatalogBytes {
		return nil, fmt.Errorf("catalog exceeds %d bytes", maxCatalogBytes)
	}
	return payload, nil
}

func signingPrivateKey(encoded string) (ed25519.PrivateKey, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(decoded) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%s must contain a base64 Ed25519 private key", signingPrivateKeyEnv)
	}
	return ed25519.PrivateKey(decoded), nil
}
