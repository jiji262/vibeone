package runtime

import (
	"sort"
	"unicode/utf8"

	"cursor/internal/usage/store"
)

const maxIndexedFieldBytes = 64 << 10

type indexedDocuments struct {
	items map[string]store.SearchDocument
}

func newIndexedDocuments() indexedDocuments {
	return indexedDocuments{items: make(map[string]store.SearchDocument)}
}

func (documents *indexedDocuments) add(artifact store.IndexableArtifact, fields map[string][]string) error {
	for field, values := range fields {
		for _, value := range values {
			if err := documents.addText(artifact, field, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (documents *indexedDocuments) addText(artifact store.IndexableArtifact, field, value string) error {
	value = safeIndexText(value)
	if value == "" {
		return nil
	}
	key := artifact.EntityType + "\x00" + artifact.EntityID + "\x00" + field
	document, exists := documents.items[key]
	if !exists {
		document = store.SearchDocument{EntityType: artifact.EntityType, EntityID: artifact.EntityID, Field: field}
	}
	document.Text = appendIndexText(document.Text, value)
	documents.items[key] = document
	return nil
}

func (documents indexedDocuments) list() []store.SearchDocument {
	keys := make([]string, 0, len(documents.items))
	for key := range documents.items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]store.SearchDocument, 0, len(keys))
	for _, key := range keys {
		items = append(items, documents.items[key])
	}
	return items
}

func appendIndexText(existing, next string) string {
	if len(existing) >= maxIndexedFieldBytes {
		return existing
	}
	if existing != "" {
		next = "\n" + next
	}
	limit := maxIndexedFieldBytes - len(existing)
	if len(next) > limit {
		next = truncateIndexText(next, limit)
	}
	return existing + next
}

func truncateIndexText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.ValidString(value[:limit]) {
		limit--
	}
	return value[:limit]
}
