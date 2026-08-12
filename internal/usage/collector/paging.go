package collector

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

const MaxScanPageFacts = 10_000

// ScanPageEmitter persists one bounded page. A page carrying a checkpoint is
// held until ScanPages returns successfully and therefore must be the last page.
type ScanPageEmitter func(usage.IngestBatch, usage.CollectReport) error

// ScanPageRequest groups the frozen candidate and its last committed cursor.
type ScanPageRequest struct {
	Candidate Candidate
	Cursor    Cursor
}

// PagedScanner streams dense histories without building one unbounded batch.
type PagedScanner interface {
	ScanPages(context.Context, ScanPageRequest, ScanPageEmitter) error
}

func validateScanPageSize(batch usage.IngestBatch) error {
	remaining := MaxScanPageFacts
	counts := []int{len(batch.Sessions), len(batch.Requests), len(batch.Attempts), len(batch.Events),
		len(batch.Artifacts), len(batch.ArtifactManifests), len(batch.Observations), len(batch.LegacyDaily),
		len(batch.PricingSnapshots)}
	for _, count := range counts {
		if count > remaining {
			return fmt.Errorf("scan page exceeds %d facts", MaxScanPageFacts)
		}
		remaining -= count
	}
	return nil
}
