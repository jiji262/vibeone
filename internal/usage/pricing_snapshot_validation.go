package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

const maxPricingSnapshotBytes = 2 << 20

type pricingSnapshotDocument struct {
	CatalogVersion string               `json:"catalogVersion"`
	Entry          pricingSnapshotEntry `json:"entry"`
}

type pricingSnapshotEntry struct {
	Provider       string                      `json:"provider"`
	BillingSurface string                      `json:"billingSurface"`
	Region         string                      `json:"region,omitempty"`
	Tier           string                      `json:"tier,omitempty"`
	CanonicalModel string                      `json:"model"`
	Aliases        []string                    `json:"aliases"`
	Family         string                      `json:"family"`
	EffectiveFrom  time.Time                   `json:"effectiveFrom"`
	EffectiveTo    *time.Time                  `json:"effectiveTo,omitempty"`
	Currency       string                      `json:"currency"`
	Unit           string                      `json:"unit"`
	ToolUnit       string                      `json:"toolUnit"`
	Rates          pricingSnapshotRates        `json:"rates"`
	LongContext    *pricingSnapshotLongContext `json:"longContext,omitempty"`
	SourceURL      string                      `json:"sourceURL"`
	SourceURLs     []string                    `json:"sourceURLs,omitempty"`
}

type pricingSnapshotRates struct {
	Input        *string `json:"input"`
	CacheRead    *string `json:"cacheRead"`
	CacheWrite   *string `json:"cacheWrite"`
	CacheWrite5m *string `json:"cacheWrite5m"`
	CacheWrite1h *string `json:"cacheWrite1h"`
	Output       *string `json:"output"`
	Tool         *string `json:"tool"`
}

type pricingSnapshotLongContext struct {
	Scope            string `json:"scope"`
	ThresholdTokens  int64  `json:"thresholdTokens"`
	InputMultiplier  string `json:"inputMultiplier"`
	OutputMultiplier string `json:"outputMultiplier"`
	Status           string `json:"status"`
}

func validatePricingSnapshot(snapshot PricingSnapshot) error {
	document, payload, err := decodePricingSnapshot(snapshot.CatalogJSON)
	if err != nil {
		return err
	}
	digest := pricingSnapshotDigest(payload)
	if snapshot.ID != "sha256:"+digest || snapshot.Version != document.CatalogVersion+":"+digest {
		return fmt.Errorf("pricing snapshot identity does not match catalog JSON")
	}
	if err := validatePricingSnapshotEntry(document); err != nil {
		return err
	}
	if !snapshot.EffectiveAt.Equal(document.Entry.EffectiveFrom) ||
		!snapshot.CreatedAt.Equal(document.Entry.EffectiveFrom) || snapshot.SourceURL != document.Entry.SourceURL {
		return fmt.Errorf("pricing snapshot metadata does not match catalog entry")
	}
	return nil
}

func decodePricingSnapshot(raw string) (pricingSnapshotDocument, []byte, error) {
	payload := []byte(raw)
	if len(payload) == 0 || len(payload) > maxPricingSnapshotBytes {
		return pricingSnapshotDocument{}, nil, fmt.Errorf("pricing snapshot requires bounded catalog JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var document pricingSnapshotDocument
	if err := decoder.Decode(&document); err != nil {
		return pricingSnapshotDocument{}, nil, fmt.Errorf("decode pricing snapshot: %w", err)
	}
	if err := requireSnapshotEOF(decoder); err != nil {
		return pricingSnapshotDocument{}, nil, err
	}
	canonical, err := json.Marshal(document)
	if err != nil || !bytes.Equal(canonical, payload) {
		return pricingSnapshotDocument{}, nil, fmt.Errorf("pricing snapshot catalog JSON is not canonical")
	}
	return document, payload, nil
}

func requireSnapshotEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("pricing snapshot catalog JSON has trailing data")
	}
	return nil
}

func validatePricingSnapshotEntry(document pricingSnapshotDocument) error {
	entry := document.Entry
	required := []string{document.CatalogVersion, entry.Provider, entry.BillingSurface, entry.Region,
		entry.Tier, entry.CanonicalModel, entry.Currency, entry.Unit, entry.SourceURL}
	for _, value := range required {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("pricing snapshot requires a normalized public catalog entry")
		}
	}
	if entry.EffectiveFrom.IsZero() || entry.EffectiveFrom.Location() != time.UTC ||
		entry.EffectiveTo != nil && entry.EffectiveTo.Location() != time.UTC {
		return fmt.Errorf("pricing snapshot entry times must be UTC")
	}
	if !sort.StringsAreSorted(entry.Aliases) || !sort.StringsAreSorted(entry.SourceURLs) {
		return fmt.Errorf("pricing snapshot entry lists must be sorted")
	}
	return nil
}

func pricingSnapshotDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
