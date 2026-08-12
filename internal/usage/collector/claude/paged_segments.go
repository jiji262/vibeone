package claude

import (
	"bytes"
	"fmt"

	"cursor/internal/usage"
)

type claudeOwnedLine struct {
	content []byte
	owner   usage.ArtifactLineOwnership
}

type claudeSegmentBuilder struct {
	current  []claudeOwnedLine
	bytes    int64
	segments []usage.ArtifactSegment
	emit     func(usage.ArtifactSegment) error
}

func newClaudeSegmentBuilder(emit func(usage.ArtifactSegment) error) *claudeSegmentBuilder {
	return &claudeSegmentBuilder{emit: emit}
}

func (builder *claudeSegmentBuilder) Seed(content []byte,
	lines []usage.ArtifactLineOwnership,
) error {
	if len(builder.current) != 0 || len(content) == 0 || len(lines) == 0 ||
		int64(len(content)) >= usage.ArtifactSegmentTargetBytes {
		return fmt.Errorf("Claude raw append tail seed is invalid")
	}
	local := int64(0)
	for _, owner := range lines {
		if owner.ByteLength <= 0 || local+owner.ByteLength > int64(len(content)) {
			return fmt.Errorf("Claude raw append tail ownership is invalid")
		}
		line := content[local : local+owner.ByteLength]
		if err := builder.Add(line, owner); err != nil {
			return err
		}
		local += owner.ByteLength
	}
	if local != int64(len(content)) {
		return fmt.Errorf("Claude raw append tail is not fully owned")
	}
	return nil
}

func (builder *claudeSegmentBuilder) Add(line []byte, owner usage.ArtifactLineOwnership) error {
	if len(line) == 0 || line[len(line)-1] != '\n' || owner.ByteLength != int64(len(line)) {
		return fmt.Errorf("Claude raw segment requires one complete line")
	}
	if len(builder.current) > 0 && (!sameClaudeOwner(builder.current[0].owner, owner) ||
		builder.bytes+int64(len(line)) > usage.ArtifactSegmentTargetBytes) {
		if err := builder.Flush(); err != nil {
			return err
		}
	}
	builder.current = append(builder.current, claudeOwnedLine{content: append([]byte(nil), line...), owner: owner})
	builder.bytes += int64(len(line))
	if builder.bytes >= usage.ArtifactSegmentTargetBytes {
		return builder.Flush()
	}
	return nil
}

func (builder *claudeSegmentBuilder) Flush() error {
	if len(builder.current) == 0 {
		return nil
	}
	var content bytes.Buffer
	lines := make([]usage.ArtifactLineOwnership, 0, len(builder.current))
	for _, line := range builder.current {
		_, _ = content.Write(line.content)
		lines = append(lines, line.owner)
	}
	first := builder.current[0].owner
	payload := content.Bytes()
	segment := usage.ArtifactSegment{ID: usage.ComputeArtifactID(payload), StartOffset: first.ByteStart,
		ByteLength: int64(len(payload)), SourceStart: first.ByteStart, FirstLine: first.LineIndex,
		LineCount: int64(len(lines)), OwnerType: first.SubjectType, OwnerID: first.SubjectID,
		OwnerConfidence: claudeOwnership(first.Confidence), Content: payload, Lines: lines}
	if err := builder.emit(segment); err != nil {
		return err
	}
	segment.Content, segment.Lines = nil, nil
	builder.segments = append(builder.segments, segment)
	builder.current, builder.bytes = nil, 0
	return nil
}

func sameClaudeOwner(left, right usage.ArtifactLineOwnership) bool {
	return left.SubjectType == right.SubjectType && left.SubjectID == right.SubjectID &&
		claudeOwnership(left.Confidence) == claudeOwnership(right.Confidence)
}

func claudeOwnership(value string) string {
	if value == "" {
		return usage.OwnershipExact
	}
	return value
}
