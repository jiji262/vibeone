package pricing

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type releaseManifest struct {
	Assets []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name        string `json:"name"`
	Digest      string `json:"digest"`
	DownloadURL string `json:"browser_download_url"`
}

type fetchSpec struct {
	endpoint  string
	limit     int64
	manifest  bool
	assetName string
}

// HTTPStatusError preserves response status for explicit no-update handling.
type HTTPStatusError struct {
	StatusCode int
}

func (err *HTTPStatusError) Error() string {
	return fmt.Sprintf("fetch price catalog: HTTP %d", err.StatusCode)
}

func prepareHTTPClient(client *http.Client, allowTestHTTP bool) *http.Client {
	copy := *client
	copy.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		return validateAssetRedirectEndpoint(request.URL.String(), allowTestHTTP)
	}
	return &copy
}

func prepareManifestHTTPClient(client *http.Client, allowTestHTTP bool) *http.Client {
	copy := *client
	copy.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		return validateManifestEndpoint(request.URL.String(), allowTestHTTP)
	}
	return &copy
}

func (updater *Updater) fetchManifest(ctx context.Context) (releaseManifest, error) {
	payload, err := updater.fetchBytes(ctx, fetchSpec{
		endpoint: updater.manifestURL, limit: maxManifestBytes, manifest: true,
	})
	if err != nil {
		return releaseManifest{}, err
	}
	return decodeReleaseManifest(payload)
}

func (updater *Updater) fetchVerifiedAsset(ctx context.Context, asset releaseAsset, limit int64) ([]byte, error) {
	expected, err := parseDigest(asset.Digest)
	if err != nil {
		return nil, err
	}
	payload, err := updater.fetchBytes(ctx, fetchSpec{
		endpoint: asset.DownloadURL, limit: limit, assetName: asset.Name,
	})
	if err != nil {
		return nil, err
	}
	if err := verifyDigest(payload, expected); err != nil {
		return nil, err
	}
	return payload, nil
}

func (updater *Updater) fetchBytes(ctx context.Context, spec fetchSpec) ([]byte, error) {
	if err := updater.validateInitialEndpoint(spec); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create price catalog request: %w", err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "VibeOne-Usage-Pricing")
	client := updater.client
	if spec.manifest {
		client = updater.manifestClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch price catalog: %w", err)
	}
	defer response.Body.Close()
	if err := updater.validateFetchResponse(response, spec); err != nil {
		return nil, err
	}
	return readFetchPayload(response, spec.limit)
}

func (updater *Updater) validateFetchResponse(response *http.Response, spec fetchSpec) error {
	if response.Request == nil {
		return fmt.Errorf("price catalog response is missing final request")
	}
	if response.Request.URL == nil {
		return fmt.Errorf("price catalog response is missing final URL")
	}
	if err := updater.validateFinalEndpoint(response.Request.URL.String(), spec); err != nil {
		return fmt.Errorf("invalid final price catalog URL: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	return nil
}

func readFetchPayload(response *http.Response, limit int64) ([]byte, error) {
	payload, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read price catalog response: %w", err)
	}
	if int64(len(payload)) > limit {
		return nil, fmt.Errorf("price catalog response exceeds %d bytes", limit)
	}
	return payload, nil
}

func (updater *Updater) validateInitialEndpoint(spec fetchSpec) error {
	if spec.manifest {
		return validateManifestEndpoint(spec.endpoint, updater.allowTestHTTP)
	}
	return validateReleaseAssetEndpoint(spec.endpoint, spec.assetName, updater.allowTestHTTP)
}

func (updater *Updater) validateFinalEndpoint(endpoint string, spec fetchSpec) error {
	if spec.manifest {
		return validateManifestEndpoint(endpoint, updater.allowTestHTTP)
	}
	return validateAssetFinalEndpoint(endpoint, spec.assetName, updater.allowTestHTTP)
}

// 目录与签名必须各恰好一份，否则无法确定是同一次发布的产物。
func uniqueCatalogAssets(assets []releaseAsset) (releaseAsset, releaseAsset, error) {
	catalog, catalogCount := namedAsset(assets, CatalogAssetName)
	signature, signatureCount := namedAsset(assets, SignatureAssetName)
	if catalogCount != 1 || signatureCount != 1 {
		return releaseAsset{}, releaseAsset{}, fmt.Errorf(
			"release must contain exactly one %s and one %s asset", CatalogAssetName, SignatureAssetName,
		)
	}
	if catalog.DownloadURL == "" || signature.DownloadURL == "" {
		return releaseAsset{}, releaseAsset{}, fmt.Errorf("release asset download URLs are required")
	}
	return catalog, signature, nil
}

func namedAsset(assets []releaseAsset, name string) (releaseAsset, int) {
	var match releaseAsset
	count := 0
	for _, asset := range assets {
		if asset.Name == name {
			match = asset
			count++
		}
	}
	return match, count
}

func parseDigest(value string) ([]byte, error) {
	hexValue, found := strings.CutPrefix(value, "sha256:")
	if !found || len(hexValue) != sha256.Size*2 || strings.ToLower(hexValue) != hexValue {
		return nil, fmt.Errorf("invalid GitHub release asset SHA-256 digest")
	}
	digest, err := hex.DecodeString(hexValue)
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub release asset SHA-256 digest: %w", err)
	}
	return digest, nil
}

func verifyDigest(payload, expected []byte) error {
	actual := sha256.Sum256(payload)
	if subtle.ConstantTimeCompare(actual[:], expected) != 1 {
		return fmt.Errorf("price catalog SHA-256 mismatch")
	}
	return nil
}
