package integration_test

import "testing"

func TestPerformanceEvidenceRejectsMissingScaleAndSlowQueries(t *testing.T) {
	evidence := performanceEvidence{
		SchemaVersion:    performanceEvidenceSchema,
		Fixture:          performanceFixture{ChecksumSHA256: "fixture-checksum", Sessions: 8_392, Events: 1_470_000, SourceBytes: 8_870_000_000},
		Hardware:         performanceHardware{OS: "darwin", Architecture: "arm64", LogicalCPUs: 8},
		Resources:        performanceResources{PeakRSSBytes: 1, PeakCPUPercent: 1, DiskBytes: 1},
		ColdImportMillis: coldImportLimitMillis + 1,
		Samples:          []performanceSample{{WarmScanMillis: warmScanLimitMillis + 1, DashboardMillis: dashboardP95LimitMillis + 1, SessionListMillis: sessionListP95LimitMillis + 1, FTSMillis: ftsP95LimitMillis + 1}},
	}
	if err := validatePerformanceEvidence(evidence); err == nil {
		t.Fatal("performance gate accepted missing five-sample evidence and violated limits")
	}
}

func TestPerformanceEvidenceAcceptsThresholdCompliantFiveSamples(t *testing.T) {
	sample := performanceSample{WarmScanMillis: warmScanLimitMillis, DashboardMillis: dashboardP95LimitMillis, SessionListMillis: sessionListP95LimitMillis, FTSMillis: ftsP95LimitMillis, Candidates: 1, Sessions: 8_392, RSSBytes: 1, DiskBytes: 1}
	evidence := performanceEvidence{
		SchemaVersion:    performanceEvidenceSchema,
		Fixture:          performanceFixture{ChecksumSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Sessions: 8_392, Events: 1_470_000, SourceBytes: 8_870_000_000},
		Hardware:         performanceHardware{OS: "darwin", Architecture: "arm64", LogicalCPUs: 8},
		Resources:        performanceResources{PeakRSSBytes: 1, PeakCPUPercent: 1, DiskBytes: 1},
		ColdImportMillis: coldImportLimitMillis,
		Samples:          []performanceSample{sample, sample, sample, sample, sample},
	}
	if err := validatePerformanceEvidence(evidence); err != nil {
		t.Fatalf("threshold-compliant evidence rejected: %v", err)
	}
}
