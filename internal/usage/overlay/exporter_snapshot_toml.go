package overlay

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

var codexExporterKeys = map[string]struct{}{
	"exporter": {}, "trace_exporter": {}, "metrics_exporter": {},
}

type snapshotTOMLScanner struct {
	data    []byte
	current []string
	index   int
	budget  *tomlParseBudget
}

func decodeCodexOTelTree(data []byte) (map[string]any, error) {
	if err := validateTOML(data); err != nil {
		return nil, errors.New("decode Codex exporter config")
	}
	root := map[string]any{}
	scanner := snapshotTOMLScanner{data: data, budget: newTOMLParseBudget()}
	for scanner.skipSpaceAndComments() {
		if scanner.data[scanner.index] == '[' {
			if err := scanner.scanHeader(root); err != nil {
				return nil, err
			}
			continue
		}
		if err := scanner.scanAssignment(root); err != nil {
			return nil, err
		}
	}
	return root, nil
}

func (s *snapshotTOMLScanner) skipSpaceAndComments() bool {
	for s.index < len(s.data) {
		if bytes.ContainsRune([]byte(" \t\r\n"), rune(s.data[s.index])) {
			s.index++
			continue
		}
		if s.data[s.index] != '#' {
			return true
		}
		for s.index < len(s.data) && s.data[s.index] != '\n' {
			s.index++
		}
	}
	return false
}

func (s *snapshotTOMLScanner) scanHeader(root map[string]any) error {
	array := bytes.HasPrefix(s.data[s.index:], []byte("[["))
	end, err := scanTOMLHeader(s.data, s.index, array)
	if err != nil {
		return err
	}
	parts, err := snapshotTOMLHeaderParts(s.data[s.index:end], array)
	if err != nil {
		return err
	}
	s.current = append(s.current[:0], parts...)
	s.index = end
	relative, relevant := codexOTelRelative(parts)
	if relevant && array {
		return fmt.Errorf("Codex exporter arrays are unsupported")
	}
	if relevant && len(relative) > 0 {
		if err := s.budget.addNodes(len(relative)); err != nil {
			return err
		}
		return ensureSnapshotTable(root, relative)
	}
	return nil
}

func (s *snapshotTOMLScanner) scanAssignment(root map[string]any) error {
	equals, err := scanAssignmentEquals(s.data, s.index)
	if err != nil {
		return err
	}
	key, err := parseTOMLKeyPath(strings.TrimSpace(string(s.data[s.index:equals])))
	if err != nil {
		return err
	}
	parser := tomlValueParser{data: s.data, index: equals + 1}
	valueStart := parser.index
	if err := parser.parseValue(); err != nil {
		return err
	}
	s.index = parser.index
	full := append(snapshotCurrentParts(s.current), key...)
	relative, relevant := codexOTelRelative(full)
	if !relevant {
		return nil
	}
	if err := s.budget.addNodes(len(relative)); err != nil {
		return err
	}
	value, err := decodeSnapshotTOMLValue(s.data[valueStart:parser.index], s.budget)
	if err != nil {
		return fmt.Errorf("decode Codex exporter value: %w", err)
	}
	return insertSnapshotValue(root, relative, value)
}

func snapshotTOMLHeaderParts(header []byte, array bool) ([]string, error) {
	text := strings.TrimSpace(string(header))
	outer := 1
	if array {
		outer = 2
	}
	if len(text) < outer*2 {
		return nil, fmt.Errorf("unterminated Codex exporter table")
	}
	return parseTOMLKeyPath(strings.TrimSpace(text[outer : len(text)-outer]))
}

func snapshotCurrentParts(current []string) []string {
	return append([]string(nil), current...)
}

func codexOTelRelative(parts []string) ([]string, bool) {
	if len(parts) == 0 || parts[0] != "otel" {
		return nil, false
	}
	if len(parts) == 1 {
		return nil, true
	}
	_, relevant := codexExporterKeys[parts[1]]
	return parts[1:], relevant
}

func ensureSnapshotTable(root map[string]any, path []string) error {
	current := root
	for _, part := range path {
		if existing, ok := current[part]; ok {
			next, ok := existing.(map[string]any)
			if !ok {
				return fmt.Errorf("Codex exporter table conflicts at %q", part)
			}
			current = next
			continue
		}
		next := map[string]any{}
		current[part] = next
		current = next
	}
	return nil
}

func insertSnapshotValue(root map[string]any, path []string, value any) error {
	if len(path) == 0 {
		inline, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("Codex otel root must be a table")
		}
		return mergeSnapshotMap(root, inline)
	}
	if err := ensureSnapshotTable(root, path[:len(path)-1]); err != nil {
		return err
	}
	current := snapshotMapAt(root, path[:len(path)-1])
	last := path[len(path)-1]
	if _, exists := current[last]; exists {
		return fmt.Errorf("duplicate Codex exporter field %q", last)
	}
	current[last] = value
	return nil
}

func snapshotMapAt(root map[string]any, path []string) map[string]any {
	current := root
	for _, part := range path {
		current = current[part].(map[string]any)
	}
	return current
}

func mergeSnapshotMap(target, source map[string]any) error {
	for key, value := range source {
		if _, relevant := codexExporterKeys[key]; !relevant {
			continue
		}
		if _, exists := target[key]; exists {
			return fmt.Errorf("duplicate Codex exporter field %q", key)
		}
		target[key] = value
	}
	return nil
}
