package overlay

import (
	"encoding/json"
	"fmt"
)

func (m *Manager) apply(source Source, current []byte) ([]byte, json.RawMessage, error) {
	switch source {
	case Claude:
		return applyClaude(current, m.options)
	case Codex:
		return applyCodex(current, m.options)
	default:
		return nil, nil, fmt.Errorf("unknown overlay source %q", source)
	}
}

func (m *Manager) restore(source Source, current []byte, owned json.RawMessage) ([]byte, []string, error) {
	switch source {
	case Claude:
		return restoreClaude(current, owned, m.options)
	case Codex:
		return restoreCodex(current, owned, m.options)
	default:
		return nil, nil, fmt.Errorf("unknown overlay source %q", source)
	}
}

func (m *Manager) validate(source Source, current []byte) error {
	switch source {
	case Claude:
		_, _, err := decodeClaude(current)
		return err
	case Codex:
		return validateCodex(current)
	default:
		return fmt.Errorf("unknown overlay source %q", source)
	}
}
