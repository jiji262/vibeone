package store

import (
	"encoding/json"
	"sort"
)

func encodeProvenanceSources(items []string) (string, error) {
	normalized := uniqueStrings(items)
	sort.Strings(normalized)
	encoded, err := json.Marshal(normalized)
	return string(encoded), err
}

func appendProvenance(items []string, values ...string) []string {
	return uniqueStrings(append(items, values...))
}
