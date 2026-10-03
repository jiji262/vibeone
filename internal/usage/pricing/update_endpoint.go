package pricing

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var strictReleaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

var releaseAssetRedirectHosts = map[string]bool{
	"objects.githubusercontent.com":         true,
	"release-assets.githubusercontent.com":  true,
	"github-releases.githubusercontent.com": true,
}

func validateManifestEndpoint(endpoint string, allowTestHTTP bool) error {
	parsed, err := parseUpdateEndpoint(endpoint, allowTestHTTP)
	if err != nil {
		return err
	}
	if allowedTestEndpoint(parsed, allowTestHTTP) {
		return nil
	}
	if !isReleaseManifestURL(parsed) {
		return fmt.Errorf("price catalog manifest must use %s", DefaultManifestURL)
	}
	return nil
}

func isReleaseManifestURL(parsed *url.URL) bool {
	if parsed.Scheme != "https" || strings.ToLower(parsed.Hostname()) != "api.github.com" {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	return len(parts) == 5 && parts[0] == "repos" && parts[1] == "jiji262" &&
		parts[2] == "vibeone" && parts[3] == "releases" && parts[4] == "latest"
}

func validateReleaseAssetEndpoint(endpoint, assetName string, allowTestHTTP bool) error {
	parsed, err := parseUpdateEndpoint(endpoint, allowTestHTTP)
	if err != nil {
		return err
	}
	if allowedTestEndpoint(parsed, allowTestHTTP) {
		return nil
	}
	if parsed.Scheme != "https" || strings.ToLower(parsed.Hostname()) != "github.com" {
		return fmt.Errorf("price catalog asset is not a trusted GitHub release URL: %q", endpoint)
	}
	return validateGitHubReleaseAssetPath(parsed, assetName)
}

func validateAssetFinalEndpoint(endpoint, assetName string, allowTestHTTP bool) error {
	parsed, err := parseUpdateEndpoint(endpoint, allowTestHTTP)
	if err != nil {
		return err
	}
	if allowedTestEndpoint(parsed, allowTestHTTP) {
		return nil
	}
	if strings.ToLower(parsed.Hostname()) == "github.com" {
		return validateGitHubReleaseAssetPath(parsed, assetName)
	}
	if parsed.Scheme != "https" || !releaseAssetRedirectHosts[strings.ToLower(parsed.Hostname())] {
		return fmt.Errorf("price catalog asset redirect is not trusted: %q", endpoint)
	}
	return nil
}

func validateAssetRedirectEndpoint(endpoint string, allowTestHTTP bool) error {
	parsed, err := parseUpdateEndpoint(endpoint, allowTestHTTP)
	if err != nil {
		return err
	}
	if allowedTestEndpoint(parsed, allowTestHTTP) {
		return nil
	}
	if strings.ToLower(parsed.Hostname()) == "github.com" {
		return validateAnyGitHubReleaseAssetPath(parsed)
	}
	if parsed.Scheme != "https" || !releaseAssetRedirectHosts[strings.ToLower(parsed.Hostname())] {
		return fmt.Errorf("price catalog asset redirect is not trusted: %q", endpoint)
	}
	return nil
}

func validateGitHubReleaseAssetPath(parsed *url.URL, assetName string) error {
	if err := validateAnyGitHubReleaseAssetPath(parsed); err != nil {
		return err
	}
	if !strings.HasSuffix(parsed.Path, "/"+assetName) {
		return fmt.Errorf("price catalog release asset name is invalid: %q", parsed.Path)
	}
	return nil
}

func validateAnyGitHubReleaseAssetPath(parsed *url.URL) error {
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if parsed.RawQuery != "" || parsed.Fragment != "" || len(parts) != 6 ||
		parts[0] != "jiji262" || parts[1] != "vibeone" || parts[2] != "releases" || parts[3] != "download" ||
		!strictReleaseTag.MatchString(parts[4]) || !isCatalogAssetName(parts[5]) {
		return fmt.Errorf("price catalog asset must use a VibeOne release download URL")
	}
	return nil
}

func isCatalogAssetName(value string) bool {
	switch value {
	case CatalogAssetName, SignatureAssetName:
		return true
	default:
		return false
	}
}

func parseUpdateEndpoint(endpoint string, allowPort bool) (*url.URL, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return nil, fmt.Errorf("invalid price catalog endpoint %q", endpoint)
	}
	if parsed.Port() != "" && !allowPort {
		return nil, fmt.Errorf("invalid price catalog endpoint %q", endpoint)
	}
	return parsed, nil
}

func allowedTestEndpoint(parsed *url.URL, allowTestHTTP bool) bool {
	return allowTestHTTP && isLoopbackHost(parsed.Hostname()) &&
		(parsed.Scheme == "http" || parsed.Scheme == "https")
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}
