package claude

import (
	"strings"
	"testing"
)

func TestWalkLinesSkipsOversizedRecordAndContinues(t *testing.T) {
	var visited []string
	partial, oversized, err := walkLines(strings.NewReader("123456789\nok\n"), 8, func(line []byte) error {
		visited = append(visited, strings.TrimSpace(string(line)))
		return nil
	})
	if err != nil || partial || oversized != 1 {
		t.Fatalf("walkLines partial/oversized/error = %v/%d/%v", partial, oversized, err)
	}
	if len(visited) != 1 || visited[0] != "ok" {
		t.Fatalf("visited = %#v, want following line", visited)
	}
}
