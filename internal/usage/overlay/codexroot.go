package overlay

import "bytes"

func codexRootOwnedRanges(data []byte) ([]byteRange, error) {
	limit := len(data)
	if headers := collectTOMLHeaders(data); len(headers) > 0 {
		limit = headers[0].start
	}
	fields, err := scanTOMLAssignments(data, 0, limit)
	if err != nil {
		return nil, err
	}
	ranges := make([]byteRange, 0)
	for _, field := range fields {
		if len(field.parts) >= 2 && field.parts[0] == "otel" && ownedCodexRootKey(field.parts[1]) {
			ranges = append(ranges, byteRange{start: field.start, end: field.end})
		}
	}
	return ranges, nil
}

func ownedCodexRootKey(key string) bool {
	for _, owned := range codexOwnedFields {
		if key == owned {
			return true
		}
	}
	return false
}

func insertCodexRootAssignments(data, assignments []byte) []byte {
	if len(assignments) == 0 {
		return data
	}
	index := len(data)
	if headers := collectTOMLHeaders(data); len(headers) > 0 {
		index = headers[0].start
	}
	root := bytes.Clone(data[:index])
	if len(root) > 0 && !bytes.HasSuffix(root, []byte{'\n'}) {
		root = append(root, '\n')
	}
	root = append(root, assignments...)
	if index < len(data) && !bytes.HasSuffix(root, []byte{'\n'}) {
		root = append(root, '\n')
	}
	return append(root, data[index:]...)
}
