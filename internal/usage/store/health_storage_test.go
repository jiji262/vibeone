package store

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestGetHealthReportsLocalStorageWithoutAbsolutePath(t *testing.T) {
	store := openTestStore(t)
	_, err := store.db.Exec(`INSERT INTO artifacts
		(id,canonical_id,content_hash,source_tool,size_bytes,captured_at,capture_level)
		VALUES ('sha256:a','artifact:a','hash:a','codex',17,1,'transport_full'),
		       ('sha256:b','artifact:b','hash:b','claude-code',23,1,'transport_full');
		INSERT INTO search_documents(entity_type,entity_id,field,content)
		VALUES ('artifact','sha256:a','raw','hello'),('artifact','sha256:b','raw','world!'),
		       ('diagnostic','unicode','raw','中文🙂')`)
	if err != nil {
		t.Fatal(err)
	}

	health, err := store.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.Storage.DatabaseBytes <= 0 {
		t.Fatalf("database bytes = %d, want positive physical size", health.Storage.DatabaseBytes)
	}
	// Artifact metadata contributes 16 bytes, ASCII content 11 bytes, and the
	// Chinese plus emoji content 10 UTF-8 bytes.
	if health.Storage.BlobBytes != 40 || health.Storage.FTSBytes != 37 {
		t.Fatalf("storage logical bytes = %#v", health.Storage)
	}
	if health.Storage.Location != "data/usage" {
		t.Fatalf("storage location = %q, want stable logical location", health.Storage.Location)
	}
	if health.Storage.Location == store.path {
		t.Fatal("storage health exposed the absolute database path")
	}
	if !health.Storage.Approximate {
		t.Fatal("storage health did not disclose its approximate snapshot contract")
	}
}

func TestDatabasePhysicalBytesIncludesSQLiteSidecars(t *testing.T) {
	directory := t.TempDir()
	path := directory + "/usage.db"
	for name, size := range map[string]int{"": 3, "-wal": 5, "-shm": 7} {
		if err := os.WriteFile(path+name, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := databasePhysicalBytes(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if got != 15 {
		t.Fatalf("database physical bytes = %d, want 15", got)
	}
}

func TestDatabasePhysicalBytesHonorsContextAndMissingSidecars(t *testing.T) {
	path := t.TempDir() + "/usage.db"
	if err := os.WriteFile(path, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := databasePhysicalBytes(ctx, path); err == nil {
		t.Fatal("databasePhysicalBytes() accepted a canceled context")
	}

	got, err := databasePhysicalBytes(context.Background(), path)
	if err != nil || got != 2 {
		t.Fatalf("databasePhysicalBytes() = %d, %v; want 2, nil", got, err)
	}
}

func TestDatabasePhysicalBytesRejectsMissingPrimaryFile(t *testing.T) {
	if _, err := databasePhysicalBytes(context.Background(), t.TempDir()+"/missing.db"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("databasePhysicalBytes() error = %v, want not-exist", err)
	}
}
