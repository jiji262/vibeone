package realtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRestartRebuildsIndexAndQuarantinesStateTail(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	record := createCorruptFanoutState(t, root)
	restarted, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	got := findFanoutRecord(t, restarted, record.FanoutID)
	if got.FanoutID != record.FanoutID || got.Attempt != record.Attempt {
		t.Fatalf("restarted record = %+v", got)
	}
	assertDurableQuarantine(t, restarted.QuarantinedTails())
}

func createCorruptFanoutState(t *testing.T, root string) FanoutRecord {
	t.Helper()
	spool, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	record := FanoutRecord{FanoutID: "keep", Protocol: "grpc", Body: []byte("body")}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	record.Attempt = 4
	if err := spool.Reschedule(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	statePath := spool.wal.statePath
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(statePath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte{0xff, 0x00, 0x01}); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	return record
}

func assertDurableQuarantine(t *testing.T, tails []CorruptTail) {
	t.Helper()
	if len(tails) != 1 {
		t.Fatalf("quarantined state tails = %#v", tails)
	}
	if _, err := os.Stat(tails[0].QuarantinePath); err != nil {
		t.Fatalf("quarantine artifact is not durable: %v", err)
	}
}
