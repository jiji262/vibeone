package pricing

import (
	"fmt"
	"os"
	"path/filepath"
)

type generationWriter func(path string, payload []byte) error

func publishGeneration(outputDir string, assets publicationAssets, write generationWriter) (PublishResult, error) {
	parent := filepath.Dir(outputDir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return PublishResult{}, fmt.Errorf("create publisher output directory: %w", err)
	}
	pattern := "." + filepath.Base(outputDir) + "-*"
	staging, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		return PublishResult{}, fmt.Errorf("create publisher staging directory: %w", err)
	}
	defer os.RemoveAll(staging)
	if err := write(filepath.Join(staging, CatalogAssetName), assets.catalog); err != nil {
		return PublishResult{}, err
	}
	if err := write(filepath.Join(staging, SignatureAssetName), assets.signature); err != nil {
		return PublishResult{}, err
	}
	if err := atomicReplace(staging, outputDir); err != nil {
		return PublishResult{}, fmt.Errorf("publish price catalog generation: %w", err)
	}
	return PublishResult{
		CatalogPath:   filepath.Join(outputDir, CatalogAssetName),
		SignaturePath: filepath.Join(outputDir, SignatureAssetName),
		CatalogDigest: assets.catalogDigest, SignatureDigest: assets.signatureDigest,
	}, nil
}
