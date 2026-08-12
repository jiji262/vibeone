package overlay

import (
	"bytes"
	"context"
	"fmt"
)

const (
	OriginalExporterConfigLimit   = 8 << 20
	originalExporterManifestLimit = OriginalExporterConfigLimit*4 + 1<<20
)

// OriginalConfig is a detached pre-overlay configuration snapshot.
type OriginalConfig struct {
	Data   []byte
	Exists bool
}

// ReadOriginalConfig returns the manifest original while an overlay is active,
// otherwise the current live configuration. Both decisions happen under the
// source's cross-process lock.
func (m *Manager) ReadOriginalConfig(source Source) (OriginalConfig, error) {
	return m.ReadOriginalConfigContext(context.Background(), source)
}

// ReadOriginalConfigContext is the cancellable production snapshot entrypoint.
func (m *Manager) ReadOriginalConfigContext(ctx context.Context, source Source) (OriginalConfig, error) {
	if m == nil || m.configPath(source) == "" {
		return OriginalConfig{}, fmt.Errorf("unknown overlay source %q", source)
	}
	if ctx == nil {
		return OriginalConfig{}, fmt.Errorf("original exporter context is required")
	}
	if err := ctx.Err(); err != nil {
		return OriginalConfig{}, err
	}
	var result OriginalConfig
	err := m.withOriginalExporterLock(ctx, source, func() error {
		if err := m.reconcileContext(ctx, source); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := m.loadOriginalExporterManifest(ctx, source)
		if err != nil {
			return err
		}
		if state != nil && state.Active {
			if len(state.OriginalBytes) > OriginalExporterConfigLimit {
				return fmt.Errorf("original exporter config exceeds size limit")
			}
			result = OriginalConfig{Data: bytes.Clone(state.OriginalBytes), Exists: state.OriginalExists}
			return nil
		}
		data, exists, err := readOptionalContext(ctx, m.configPath(source), OriginalExporterConfigLimit)
		result = OriginalConfig{Data: bytes.Clone(data), Exists: exists}
		return err
	})
	return result, err
}

func (m *Manager) loadOriginalExporterManifest(ctx context.Context, source Source) (*manifest, error) {
	data, exists, err := readOptionalContext(ctx, m.manifestPath(source), originalExporterManifestLimit)
	if err != nil {
		return nil, fmt.Errorf("read overlay manifest: %w", err)
	}
	return decodeManifestSnapshot(source, fileSnapshot{Exists: exists, Data: data})
}

// CodexExporterConfig is the strict subset of Codex OTel exporter settings
// needed to reproduce the user's original transport.
type CodexExporterConfig struct {
	Protocol    string
	Endpoint    string
	Headers     map[string]string
	TLS         CodexExporterTLS
	ContentType string
}

type CodexExporterTLS struct {
	CAFile, ClientCertFile, ClientKeyFile string
}

// CodexOriginalExporters keeps each Codex signal independent.
type CodexOriginalExporters struct {
	Logs, Traces, Metrics *CodexExporterConfig
}
