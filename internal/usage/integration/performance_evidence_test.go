package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func validatePerformanceEvidence(evidence performanceEvidence) error {
	if evidence.SchemaVersion != performanceEvidenceSchema || len(evidence.Samples) != performanceSamples {
		return fmt.Errorf("performance evidence needs schema %d and %d warm samples", performanceEvidenceSchema, performanceSamples)
	}
	if !validSHA256(evidence.Fixture.ChecksumSHA256) || evidence.Fixture.Sessions < 8_392 || evidence.Fixture.Events < 1_470_000 || evidence.Fixture.SourceBytes < 8_870_000_000 {
		return fmt.Errorf("performance evidence is missing the frozen corpus scale or checksum")
	}
	if evidence.Hardware.OS == "" || evidence.Hardware.Architecture == "" || evidence.Hardware.LogicalCPUs < 1 {
		return fmt.Errorf("performance evidence is missing hardware fields")
	}
	if evidence.Resources.PeakRSSBytes < 1 || evidence.Resources.DiskBytes < 1 {
		return fmt.Errorf("performance evidence is missing RSS or disk measurements")
	}
	if evidence.ColdImportMillis > coldImportLimitMillis {
		return fmt.Errorf("cold import %dms exceeds %dms", evidence.ColdImportMillis, coldImportLimitMillis)
	}
	return validatePerformanceSamples(evidence.Samples)
}

func validSHA256(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == sha256.Size*2 && err == nil
}

func validatePerformanceSamples(samples []performanceSample) error {
	for _, sample := range samples {
		if sample.Sessions < 8_392 || sample.Candidates < 1 || sample.RSSBytes < 1 || sample.DiskBytes < 1 {
			return fmt.Errorf("performance sample is missing scale or resource measurements")
		}
	}
	limits := []struct {
		name   string
		values []int64
		limit  int64
	}{
		{"warm scan", sampleValues(samples, func(s performanceSample) int64 { return s.WarmScanMillis }), warmScanLimitMillis},
		{"dashboard", sampleValues(samples, func(s performanceSample) int64 { return s.DashboardMillis }), dashboardP95LimitMillis},
		{"session list", sampleValues(samples, func(s performanceSample) int64 { return s.SessionListMillis }), sessionListP95LimitMillis},
		{"FTS", sampleValues(samples, func(s performanceSample) int64 { return s.FTSMillis }), ftsP95LimitMillis},
	}
	for _, item := range limits {
		if value := p95(item.values); value > item.limit {
			return fmt.Errorf("%s p95 %dms exceeds %dms", item.name, value, item.limit)
		}
	}
	return nil
}

func sampleValues(samples []performanceSample, value func(performanceSample) int64) []int64 {
	result := make([]int64, 0, len(samples))
	for _, sample := range samples {
		result = append(result, value(sample))
	}
	return result
}

func p95(values []int64) int64 {
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[(95*len(sorted)+99)/100-1]
}

func requirePerformanceRoots(root string) error {
	for _, name := range []string{"claude", "codex"} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || !info.IsDir() {
			return fmt.Errorf("performance fixture needs %s directory", name)
		}
	}
	return nil
}

func directoryBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func mustDirectoryBytes(t *testing.T, root string) int64 {
	t.Helper()
	bytes, err := directoryBytes(root)
	if err != nil {
		t.Fatal(err)
	}
	return bytes
}

func writePerformanceEvidence(t *testing.T, evidence performanceEvidence) {
	t.Helper()
	content, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("usage performance evidence: %s", content)
	path := os.Getenv("CURSORHUB_USAGE_PERF_EVIDENCE")
	if path == "" {
		return
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absolute, append(content, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
