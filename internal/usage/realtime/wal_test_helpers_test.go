package realtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testEnvelope(producer string, sequence uint64) CaptureEnvelope {
	return CaptureEnvelope{
		EnvelopeID: "envelope-" + time.Unix(int64(sequence), 0).UTC().Format("150405"),
		ProducerID: producer,
		Sequence:   sequence,
		Source:     "relay",
		Kind:       "request",
		OccurredAt: time.Unix(int64(sequence), 0).UTC(),
	}
}

func stringID(index int) string {
	return fmt.Sprintf("fanout-%d", index)
}

func directoryBytes(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	if err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			info, infoErr := entry.Info()
			if infoErr == nil {
				total += info.Size()
			}
			return infoErr
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return total
}

func replayFanoutAttempt(t *testing.T, spool *FanoutSpool, id string) uint32 {
	t.Helper()
	var attempt uint32
	if err := spool.Replay(context.Background(), func(_ context.Context, record FanoutRecord) error {
		if record.FanoutID == id {
			attempt = record.Attempt
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return attempt
}
