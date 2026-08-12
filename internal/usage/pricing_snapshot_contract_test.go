package usage

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPricingSnapshotValidationRequiresContentAddressedPublicDocument(t *testing.T) {
	rate := "1"
	document := pricingSnapshotDocument{CatalogVersion: "v1", Entry: pricingSnapshotEntry{
		Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt", EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Currency: "USD", Unit: "USD/MTok", Rates: pricingSnapshotRates{Input: &rate},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt",
	}}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	sum := sha256.Sum256([]byte(payload))
	digest := fmt.Sprintf("%x", sum)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	valid := PricingSnapshot{ID: "sha256:" + digest, Version: "v1:" + digest,
		EffectiveAt: at, CatalogJSON: payload, SourceURL: document.Entry.SourceURL, CreatedAt: at}
	if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete,
		PricingSnapshots: []PricingSnapshot{valid}}); err != nil {
		t.Fatalf("valid pricing snapshot rejected: %v", err)
	}
	invalid := valid
	invalid.CatalogJSON = strings.Replace(payload, `"family":""`, `"family":"","secret":"TOKEN"`, 1)
	secretSum := sha256.Sum256([]byte(invalid.CatalogJSON))
	secretDigest := fmt.Sprintf("%x", secretSum)
	invalid.ID, invalid.Version = "sha256:"+secretDigest, "v1:"+secretDigest
	if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete,
		PricingSnapshots: []PricingSnapshot{invalid}}); err == nil {
		t.Fatal("pricing snapshot containing a non-catalog field was accepted")
	}
}
