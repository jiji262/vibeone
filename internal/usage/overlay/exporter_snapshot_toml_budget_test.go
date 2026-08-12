package overlay

import (
	"strings"
	"testing"
)

func TestDecodeSnapshotTOMLValueDepthBudget(t *testing.T) {
	for _, depth := range []int{tomlMaxDepth, tomlMaxDepth + 1} {
		value := strings.Repeat("{ key = ", depth) + "true" + strings.Repeat(" }", depth)
		_, err := decodeSnapshotTOMLValue([]byte(value), newTOMLParseBudget())
		if depth == tomlMaxDepth && err != nil {
			t.Fatalf("snapshot TOML depth at budget rejected: %v", err)
		}
		if depth > tomlMaxDepth && err == nil {
			t.Fatal("snapshot TOML depth beyond budget accepted")
		}
	}
}

func TestDecodeSnapshotTOMLValueNodeBudget(t *testing.T) {
	atLimit := newTOMLParseBudget()
	if err := atLimit.addNodes(tomlMaxNodes - 1); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeSnapshotTOMLValue([]byte("true"), atLimit); err != nil {
		t.Fatalf("snapshot TOML node at budget rejected: %v", err)
	}
	overLimit := newTOMLParseBudget()
	if err := overLimit.addNodes(tomlMaxNodes); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeSnapshotTOMLValue([]byte("true"), overLimit); err == nil {
		t.Fatal("snapshot TOML node beyond budget accepted")
	}
}
