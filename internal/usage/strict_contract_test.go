package usage

import (
	"encoding/json"
	"testing"
)

func TestSettingsUpdateRequiresWritableFields(t *testing.T) {
	for _, fixture := range []string{"null", `{}`, `{"sources":null,"scanIntervalMinutes":1,"backfillDays":1}`, `{"sources":{},"scanIntervalMinutes":null,"backfillDays":1}`} {
		var update SettingsUpdate
		if err := json.Unmarshal([]byte(fixture), &update); err == nil {
			t.Fatalf("settings update must reject %s", fixture)
		}
	}
}

func TestDashboardFilterStrictWireContract(t *testing.T) {
	valid := `{"fromUTC":"2026-08-09T00:00:00Z","toUTC":"2026-08-10T00:00:00Z","timezone":"UTC","pricingMode":"snapshot","terminals":["tty"]}`
	var filter DashboardFilter
	if err := json.Unmarshal([]byte(valid), &filter); err != nil {
		t.Fatalf("decode dashboard filter: %v", err)
	}
	for _, fixture := range []string{
		`null`, `{"fromUTC":"2026-08-10T00:00:00Z","toUTC":"2026-08-09T00:00:00Z","timezone":"UTC","pricingMode":"snapshot"}`,
		`{"fromUtc":"2026-08-09T00:00:00Z","toUTC":"2026-08-10T00:00:00Z","timezone":"UTC","pricingMode":"snapshot"}`,
		`{"fromUTC":null,"toUTC":"2026-08-10T00:00:00Z","timezone":"UTC","pricingMode":"snapshot"}`,
	} {
		if err := json.Unmarshal([]byte(fixture), &filter); err == nil {
			t.Fatalf("dashboard filter must reject %s", fixture)
		}
	}
}

func TestScanRequestStrictWireContract(t *testing.T) {
	var request ScanRequest
	if err := json.Unmarshal([]byte(`{"sourceIDs":["codex"],"mode":"scan"}`), &request); err != nil {
		t.Fatalf("decode scan request: %v", err)
	}
	for _, fixture := range []string{`null`, `{}`, `{"sourceIDs":null,"mode":"scan"}`, `{"sourceIDs":[],"mode":null}`, `{"sourceIds":[],"mode":"scan"}`} {
		if err := json.Unmarshal([]byte(fixture), &request); err == nil {
			t.Fatalf("scan request must reject %s", fixture)
		}
	}
}

func TestDashboardFilterCompatibilityDefaultsAndDuplicateRejection(t *testing.T) {
	var filter DashboardFilter
	if err := json.Unmarshal([]byte(`{"fromUTC":"2026-08-09T00:00:00+08:00","toUTC":"2026-08-10T00:00:00+08:00"}`), &filter); err != nil {
		t.Fatalf("decode compatible dashboard filter: %v", err)
	}
	if filter.Timezone != "UTC" || filter.PricingMode != PricingModeSnapshot || filter.FromUTC.Location().String() != "UTC" {
		t.Fatal("missing timezone and pricing mode must use canonical defaults")
	}
	if err := json.Unmarshal([]byte(`{"fromUTC":"2026-08-09T00:00:00Z","fromUTC":"2026-08-10T00:00:00Z","toUTC":"2026-08-11T00:00:00Z"}`), &filter); err == nil {
		t.Fatal("duplicate filter key must be rejected")
	}
}

func TestScanRequestRejectsUnknownSources(t *testing.T) {
	for _, fixture := range []string{`{"sourceIDs":["relay"],"mode":"scan"}`, `{"sourceIDs":["unknown"],"mode":"scan"}`} {
		var request ScanRequest
		if err := json.Unmarshal([]byte(fixture), &request); err == nil {
			t.Fatalf("scan request must reject %s", fixture)
		}
	}
}
