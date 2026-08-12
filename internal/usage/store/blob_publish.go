package store

import (
	"fmt"

	"cursor/internal/usage"
)

func (store *localBlobStore) publishPreparedBlob(tempRelative, id string, size int64) (usage.Artifact, error) {
	if isShreddedArtifact(id) {
		_ = removeUsageFile(tempRelative)
		return usage.Artifact{}, fmt.Errorf("usage artifact was deleted")
	}
	if err := publishBlobTemp(tempRelative, id); err != nil {
		_ = removeUsageFile(tempRelative)
		return usage.Artifact{}, err
	}
	markPendingArtifact(id)
	return usage.Artifact{
		ID: id, SourceID: usage.SourceRelay, SizeBytes: size,
		CapturedAt: store.now().UTC(), CaptureLevel: usage.CaptureLevelTransportFull,
	}, nil
}
