package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage"
)

func TestPricedIngestForwardsDiagnosticGap(t *testing.T) {
	projector, _ := NewPricing(&catalogRuntimeStub{catalog: pricedIngestCatalog("1")})
	sink := &pricedDiagnosticSink{}
	ingest, err := NewPricedIngest(sink, projector)
	if err != nil {
		t.Fatal(err)
	}
	gap := usage.DataGap{ID: "runtime-gap", SourceID: "runtime"}
	if err := ingest.RecordDiagnosticGap(context.Background(), gap); err != nil {
		t.Fatal(err)
	}
	if sink.gap != gap {
		t.Fatalf("forwarded gap = %#v", sink.gap)
	}
}

type pricedDiagnosticSink struct {
	pricedIngestSink
	gap usage.DataGap
}

func (sink *pricedDiagnosticSink) RecordDiagnosticGap(_ context.Context, gap usage.DataGap) error {
	sink.gap = gap
	return nil
}
