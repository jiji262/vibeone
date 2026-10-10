package pricing

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultManifestURL = "https://api.github.com/repos/jiji262/vibeone/releases/latest"
	CatalogAssetName   = "vibeone-usage-price-catalog.json"
	SignatureAssetName = CatalogAssetName + ".sig"

	maxManifestBytes    = 4 << 20
	maxCatalogBytes     = 2 << 20
	maxSignatureBytes   = 8 << 10
	defaultCheckTimeout = 10 * time.Second
)

// UpdateConfig configures the explicit manual catalog check.
type UpdateConfig struct {
	Client              *http.Client
	ManifestURL         string
	CatalogPath         string
	Aliases             map[string]string
	Timeout             time.Duration
	Now                 func() time.Time
	AllowTestHTTP       bool
	Community           *CommunityFetcher                    // 可选:LiteLLM 社区价格表;为空时只用精选表
	BeforeInstall       func(context.Context, Catalog) error // 可选:见 prepareInstall
	allowTestFilesystem bool
}

// CheckInput supplies the latest aliases and effective instant for one check.
type CheckInput struct {
	Aliases map[string]string
	At      time.Time
}

// Updater performs network and disk work only when Check is explicitly called.
type Updater struct {
	client           *http.Client
	manifestClient   *http.Client
	manifestURL      string
	catalogPath      string
	aliases          map[string]string
	timeout          time.Duration
	now              func() time.Time
	allowTestHTTP    bool
	trustedKeys      map[string]ed25519.PublicKey
	storage          catalogStorage
	community        *CommunityFetcher
	beforeInstall    func(context.Context, Catalog) error
	installedWarning installedCatalogWarning // 已安装表不可用时只记一次 app.log
	catalogCache     currentCatalogCache     // CurrentCatalog 按文件指纹缓存,Check 安装后作废
}

// UpdateResult identifies the catalog installed by one successful check.
type UpdateResult struct {
	CatalogVersion string `json:"catalogVersion"`
	Digest         string `json:"digest"`
	CatalogPath    string `json:"catalogPath"`
	Updated        bool   `json:"updated"`
	Message        string `json:"message,omitempty"`
}

type verifiedCatalogUpdate struct {
	payload []byte
	catalog Catalog
	asset   releaseAsset
}

// NewUpdater validates local configuration without performing I/O or network.
func NewUpdater(config UpdateConfig) (*Updater, error) {
	return newUpdater(config, embeddedTrustedKeys())
}

func newUpdater(config UpdateConfig, trustedKeys map[string]ed25519.PublicKey) (*Updater, error) {
	if strings.TrimSpace(config.CatalogPath) == "" {
		return nil, fmt.Errorf("catalog path is required")
	}
	storage, err := newCatalogStorage(config.CatalogPath, config.allowTestFilesystem)
	if err != nil {
		return nil, err
	}
	manifestURL := config.ManifestURL
	if manifestURL == "" {
		manifestURL = DefaultManifestURL
	}
	if err := validateManifestEndpoint(manifestURL, config.AllowTestHTTP); err != nil {
		return nil, err
	}
	client := config.Client
	if client == nil {
		client = http.DefaultClient
	}
	client = prepareHTTPClient(client, config.AllowTestHTTP)
	manifestClient := prepareManifestHTTPClient(client, config.AllowTestHTTP)
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultCheckTimeout
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Updater{
		client: client, manifestClient: manifestClient, manifestURL: manifestURL, catalogPath: config.CatalogPath,
		aliases: cloneAliases(config.Aliases), timeout: timeout, now: now,
		allowTestHTTP: config.AllowTestHTTP, trustedKeys: cloneTrustedKeys(trustedKeys),
		storage: storage, community: config.Community, beforeInstall: config.BeforeInstall,
	}, nil
}

// Check explicitly fetches, authenticates, and atomically installs one catalog.
func (updater *Updater) Check(ctx context.Context, input CheckInput) (UpdateResult, error) {
	checkContext, cancel := context.WithTimeout(ctx, updater.timeout)
	defer cancel()
	manifest, err := updater.fetchManifest(checkContext)
	if err != nil {
		var statusError *HTTPStatusError
		if errors.As(err, &statusError) && statusError.StatusCode == http.StatusNotFound {
			return UpdateResult{Updated: false, Message: "no price catalog update is currently available"}, nil
		}
		return UpdateResult{}, err
	}
	update, err := updater.fetchCatalogUpdate(checkContext, manifest)
	if err != nil {
		return UpdateResult{}, err
	}
	at := input.At
	if at.IsZero() {
		at = updater.now()
	}
	if err := validateInstallableCatalog(update.catalog, at, updater.checkAliases(input)); err != nil {
		return UpdateResult{}, err
	}
	if err := updater.prepareInstall(checkContext, update.catalog); err != nil {
		return UpdateResult{}, err
	}
	install, err := updater.storage.Install(checkContext, catalogCandidate{payload: update.payload, catalog: update.catalog})
	// 装没装成都作废:安装失败也可能已经替换了文件。
	updater.catalogCache.invalidate()
	if err != nil {
		return UpdateResult{}, err
	}
	if !install {
		return UpdateResult{
			CatalogVersion: update.catalog.Version, Digest: update.asset.Digest,
			CatalogPath: updater.catalogPath, Updated: false, Message: "price catalog is already current",
		}, nil
	}
	return UpdateResult{
		CatalogVersion: update.catalog.Version, Digest: update.asset.Digest,
		CatalogPath: updater.catalogPath, Updated: true,
	}, nil
}

func (updater *Updater) fetchCatalogUpdate(ctx context.Context, manifest releaseManifest) (verifiedCatalogUpdate, error) {
	catalogAsset, signatureAsset, err := uniqueCatalogAssets(manifest.Assets)
	if err != nil {
		return verifiedCatalogUpdate{}, err
	}
	payload, err := updater.fetchVerifiedAsset(ctx, catalogAsset, maxCatalogBytes)
	if err != nil {
		return verifiedCatalogUpdate{}, err
	}
	signature, err := updater.fetchVerifiedAsset(ctx, signatureAsset, maxSignatureBytes)
	if err != nil {
		return verifiedCatalogUpdate{}, err
	}
	if err := verifyCatalogSignature(payload, signature, updater.trustedKeys); err != nil {
		return verifiedCatalogUpdate{}, err
	}
	catalog, err := ParseCatalog(payload)
	return verifiedCatalogUpdate{payload: payload, catalog: catalog, asset: catalogAsset}, err
}

// prepareInstall 在候选表通过校验、安装之前调用 BeforeInstall,返回错误则不安装。已安装表与 main 构建共用,
// 设置借它先把候选表下 main 会校验不过的别名挪出 main 读的那一行。
func (updater *Updater) prepareInstall(ctx context.Context, candidate Catalog) error {
	if updater.beforeInstall == nil {
		return nil
	}
	if err := updater.beforeInstall(ctx, cloneCatalog(candidate)); err != nil {
		return fmt.Errorf("prepare price catalog install: %w", err)
	}
	return nil
}

func (updater *Updater) checkAliases(input CheckInput) map[string]string {
	if input.Aliases != nil {
		return cloneAliases(input.Aliases)
	}
	return cloneAliases(updater.aliases)
}

func validateInstallableCatalog(catalog Catalog, at time.Time, aliases map[string]string) error {
	if !hasEffectiveEntry(catalog, at) {
		return fmt.Errorf("price catalog has no official entries effective at %s", at.UTC().Format(time.RFC3339))
	}
	// 与设置页投影同一规则:键已是新表官方模型名的别名查价时不起作用,不因它拒装。
	return ValidateAliasesAgainstCatalog(catalog, at, withoutSupersededAliases(catalog, at, aliases))
}

func hasEffectiveEntry(catalog Catalog, at time.Time) bool {
	for _, entry := range catalog.Entries {
		if effectiveAt(entry, at) {
			return true
		}
	}
	return false
}

func cloneAliases(aliases map[string]string) map[string]string {
	copy := make(map[string]string, len(aliases))
	for alias, target := range aliases {
		copy[alias] = target
	}
	return copy
}

func cloneTrustedKeys(keys map[string]ed25519.PublicKey) map[string]ed25519.PublicKey {
	copy := make(map[string]ed25519.PublicKey, len(keys))
	for keyID, key := range keys {
		copy[keyID] = append(ed25519.PublicKey(nil), key...)
	}
	return copy
}
