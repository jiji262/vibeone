package overlay

import (
	"fmt"
	"strings"
	"testing"
)

func TestCanonicalTOMLHeaderSeparatesNULQuotedKeyFromPath(t *testing.T) {
	quoted, _, err := canonicalTOMLHeader([]byte(`["otel\u0000exporter"]`))
	if err != nil {
		t.Fatalf("canonicalize quoted key: %v", err)
	}
	path, _, err := canonicalTOMLHeader([]byte("[otel.exporter]"))
	if err != nil {
		t.Fatalf("canonicalize dotted path: %v", err)
	}
	if quoted == path {
		t.Fatal("NUL-containing single key aliases a two-part path")
	}
}

func TestValidateTOMLSeparatesNULQuotedKeyFromDottedPath(t *testing.T) {
	data := []byte("[otel]\nexporter = \"none\"\n\n[\"otel\\u0000exporter\"]\nenabled = true\n")
	if err := validateTOML(data); err != nil {
		t.Fatalf("legal NUL-containing quoted key conflicts with dotted path: %v", err)
	}
}

func TestValidateTOMLRejectsActualDuplicateQuotedTable(t *testing.T) {
	data := []byte("[otel]\nname = \"first\"\n\n[\"otel\"]\nname = \"second\"\n")
	if err := validateTOML(data); err == nil {
		t.Fatal("real duplicate table was accepted")
	}
}

func TestValidateTOMLKeyPathBudget(t *testing.T) {
	for _, count := range []int{tomlMaxKeyParts, tomlMaxKeyParts + 1} {
		parts := make([]string, count)
		for index := range parts {
			parts[index] = "part"
		}
		err := validateTOML([]byte(strings.Join(parts, ".") + " = 1\n"))
		if count == tomlMaxKeyParts && err != nil {
			t.Fatalf("key path at budget rejected: %v", err)
		}
		if count > tomlMaxKeyParts && err == nil {
			t.Fatal("key path beyond budget was accepted")
		}
	}
}

func TestValidateTOMLDepthBudget(t *testing.T) {
	for _, depth := range []int{tomlMaxDepth, tomlMaxDepth + 1} {
		data := []byte(strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth) + "\n")
		err := validateTOML(append([]byte("value = "), data...))
		if depth == tomlMaxDepth && err != nil {
			t.Fatalf("depth at budget rejected: %v", err)
		}
		if depth > tomlMaxDepth && err == nil {
			t.Fatal("depth beyond budget was accepted")
		}
	}
}

func TestTOMLSemanticNodeBudget(t *testing.T) {
	for _, count := range []int{tomlMaxNodes, tomlMaxNodes + 1} {
		semantic := newTOMLSemantic()
		var err error
		for index := 0; index < count; index++ {
			err = semantic.assign([]string{fmt.Sprintf("key%d", index)})
			if err != nil {
				break
			}
		}
		if count == tomlMaxNodes && err != nil {
			t.Fatalf("semantic nodes at budget rejected: %v", err)
		}
		if count > tomlMaxNodes && err == nil {
			t.Fatal("semantic nodes beyond budget were accepted")
		}
	}
}

func TestTOMLValueParserArrayNodeBudget(t *testing.T) {
	for _, count := range []int{tomlMaxNodes - 1, tomlMaxNodes} {
		parser := tomlValueParser{data: tomlArrayValues(count)}
		err := parser.parseValue()
		if count == tomlMaxNodes-1 && err != nil {
			t.Fatalf("array with %d parsed nodes rejected: %v", tomlMaxNodes, err)
		}
		if count == tomlMaxNodes && err == nil {
			t.Fatalf("array beyond %d parsed nodes was accepted", tomlMaxNodes)
		}
	}
}

func tomlArrayValues(count int) []byte {
	var data strings.Builder
	data.WriteByte('[')
	for index := 0; index < count; index++ {
		if index > 0 {
			data.WriteByte(',')
		}
		data.WriteByte('0')
	}
	return append([]byte(data.String()), ']')
}

func TestCodexNULQuotedKeyIsUnownedAndRoundTrips(t *testing.T) {
	quoted := []byte(`["otel\u0000exporter"]`)
	header, valid := parseCollectedHeader(quoted)
	if !valid || header.otel {
		t.Fatalf("quoted NUL key was classified as OTel: %#v", header)
	}

	manager, paths := newTestManager(t, nil)
	original := []byte("[otel]\nexporter = \"none\"\n\n" + string(quoted) + "\nvalue = true\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	if err := manager.Disable(Codex); err != nil {
		t.Fatalf("disable Codex overlay: %v", err)
	}
	assertFileBytes(t, paths.CodexConfig, original)
}
