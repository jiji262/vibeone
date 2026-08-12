//go:build !windows

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage/overlay"
)

func TestOriginalExporterTLSRejectsSymlinkedAncestorWithoutPathLeak(t *testing.T) {
	root := t.TempDir()
	realDirectory := filepath.Join(root, "private")
	if err := os.Mkdir(realDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	certificate := filepath.Join(realDirectory, "secret.pem")
	if err := os.WriteFile(certificate, []byte("SECRET_CERT_CONTENT"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkedDirectory := filepath.Join(root, "linked")
	if err := os.Symlink(realDirectory, linkedDirectory); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	path := filepath.Join(linkedDirectory, "secret.pem")
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"https://collector.example:4317","OTEL_EXPORTER_OTLP_CERTIFICATE":"` + path + `"}}`)
	_, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err == nil || strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "SECRET_CERT_CONTENT") {
		t.Fatalf("symlinked ancestor error = %v", err)
	}
}
