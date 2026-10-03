package pricing

import (
	"strings"
	"testing"
)

func TestReleaseAssetRouteAcceptsPublishedAssetNames(t *testing.T) {
	for _, endpoint := range []string{
		"https://github.com/jiji262/vibeone/releases/download/v1.2.3/" + CatalogAssetName,
		"https://github.com/jiji262/vibeone/releases/download/v1.2.3/" + SignatureAssetName,
	} {
		if err := validateAssetRedirectEndpoint(endpoint, false); err != nil {
			t.Fatalf("release asset route %q rejected: %v", endpoint, err)
		}
		if err := validateReleaseAssetEndpoint(endpoint, endpointAssetName(endpoint), false); err != nil {
			t.Fatalf("release asset endpoint %q rejected: %v", endpoint, err)
		}
	}
}

func endpointAssetName(endpoint string) string {
	at := strings.LastIndex(endpoint, "/")
	return endpoint[at+1:]
}

func TestReleaseAssetRouteStillRejectsForeignRepositoriesAndAssets(t *testing.T) {
	for _, endpoint := range []string{
		"https://github.com/attacker/vibeone/releases/download/v1.2.3/" + CatalogAssetName,
		"https://github.com/jiji262/vibeone-evil/releases/download/v1.2.3/" + CatalogAssetName,
		"https://github.com/jiji262/vibeone/releases/download/v1.2.3/evil.json",
		"https://github.com/jiji262/vibeone/releases/download/main/" + CatalogAssetName,
	} {
		if err := validateAssetRedirectEndpoint(endpoint, false); err == nil {
			t.Fatalf("release asset route %q accepted", endpoint)
		}
	}
}

func TestManifestRouteAcceptsTheReleaseManifestURL(t *testing.T) {
	if err := validateManifestEndpoint(DefaultManifestURL, false); err != nil {
		t.Fatalf("manifest route %q rejected: %v", DefaultManifestURL, err)
	}
}

func TestManifestRouteStillRejectsForeignOwnersAndPaths(t *testing.T) {
	for _, endpoint := range []string{
		"https://api.github.com/repos/attacker/vibeone/releases/latest",
		"https://api.github.com/repos/jiji262/vibeone-evil/releases/latest",
		"https://api.github.com/repos/jiji262/vibeone/releases/tags/v1.2.3",
		"https://api.github.com/repos/jiji262/vibeone/releases/latest?x=1",
		"https://evil.example/repos/jiji262/vibeone/releases/latest",
		"http://api.github.com/repos/jiji262/vibeone/releases/latest",
	} {
		if err := validateManifestEndpoint(endpoint, false); err == nil {
			t.Fatalf("manifest route %q accepted", endpoint)
		}
	}
}
