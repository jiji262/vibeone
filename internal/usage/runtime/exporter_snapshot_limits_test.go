package runtime

import (
	"bytes"
	"context"
	"testing"

	"cursor/internal/usage/overlay"
)

func TestParseOriginalExporterConfigLimit(t *testing.T) {
	boundary := bytes.Repeat([]byte{' '}, overlay.OriginalExporterConfigLimit)
	if _, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, boundary); err != nil {
		t.Fatalf("boundary config rejected: %v", err)
	}
	overLimit := append(boundary, ' ')
	if _, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, overLimit); err == nil {
		t.Fatal("oversize original exporter config accepted")
	}
}
