package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestBlobPutDeduplicatesRawBytes(t *testing.T) {
	setUsageHome(t)
	payload := bytes.Repeat([]byte("vibeone-usage\x00"), 4096)
	store := NewBlobStore()

	first, err := store.Put(context.Background(), bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Put(context.Background(), bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, first, second)
	wantID := fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
	if first.ID != wantID || second.ID != wantID || first.SizeBytes != int64(len(payload)) {
		t.Fatalf("artifacts = %#v / %#v, want id %q and size %d", first, second, wantID, len(payload))
	}
	if first.SourceID != usage.SourceRelay || first.CaptureLevel != usage.CaptureLevelTransportFull || first.CapturedAt.IsZero() || first.CapturedAt.Location() != first.CapturedAt.UTC().Location() {
		t.Fatalf("capture metadata = %#v", first)
	}
	assertSingleBlob(t, wantID)
}

func TestBlobPutWhileMutationLockedDoesNotRelock(t *testing.T) {
	setUsageHome(t)
	store := NewBlobStore().(*localBlobStore)
	usageMutationMu.Lock()
	artifact, err := store.putWhileMutationLocked(context.Background(), strings.NewReader("locked publish"))
	usageMutationMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	reader, err := store.Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if string(got) != "locked publish" {
		t.Fatalf("published content = %q", got)
	}
}

func TestBlobOpenRestoresExactBytes(t *testing.T) {
	setUsageHome(t)
	payload := bytes.Repeat([]byte("line one\nline two\x00\xff\n"), 4096)
	store := NewBlobStore()
	artifact, err := store.Put(context.Background(), bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)

	reader, err := store.Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(got, payload) {
		t.Fatalf("open = %q, readErr=%v closeErr=%v", got, readErr, closeErr)
	}
}

func TestBlobOpenAuthenticatesBeforeReturning(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	id := "sha256:" + strings.Repeat("b", 64)
	path, err := appdata.UsageBlobPath(id)
	if err != nil {
		t.Fatal(err)
	}
	writeCompressedFixture(t, path, []byte("valid gzip under the wrong digest"))

	reader, err := NewBlobStore().Open(context.Background(), id)
	if reader != nil {
		_ = reader.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("Open returned reader=%T err=%v before authentication", reader, err)
	}
}

func TestBlobRejectsUnsafeAndSymlinkIDs(t *testing.T) {
	setUsageHome(t)
	store := NewBlobStore()
	if _, err := store.Open(context.Background(), "sha256:../escape"); err == nil || !strings.Contains(err.Error(), "validate usage blob ID") {
		t.Fatalf("unsafe artifact ID error = %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	id := "sha256:" + fmt.Sprintf("%064x", 7)
	path, err := appdata.UsageBlobPath(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "outside.gz")
	if err := os.WriteFile(target, []byte("not a blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(context.Background(), id); err == nil {
		t.Fatal("symlink blob must be rejected")
	}
}

func TestBlobPutRejectsSymlinkCASRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	setUsageHome(t)
	root := appdata.UsageBlobsRootPath()
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBlobStore().Put(context.Background(), bytes.NewReader([]byte("private"))); err == nil {
		t.Fatal("symlink CAS root must be rejected")
	}
}

func TestBlobOpenRejectsSymlinkCASRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	setUsageHome(t)
	store := NewBlobStore()
	artifact, err := store.Put(context.Background(), bytes.NewReader([]byte("private")))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	root := appdata.UsageBlobsRootPath()
	realRoot := root + "-real"
	if err := os.Rename(root, realRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realRoot, root); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(context.Background(), artifact.ID); err == nil {
		t.Fatal("open through symlink CAS root must be rejected")
	}
}

func TestBlobFileIsOwnerOnly(t *testing.T) {
	setUsageHome(t)
	artifact, err := NewBlobStore().Put(context.Background(), bytes.NewReader([]byte("private")))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	path, err := appdata.UsageBlobPath(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("blob mode = %o, want 600", info.Mode().Perm())
	}
	entries, err := os.ReadDir(appdata.UsageTempRootPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("successful put left temp files: %v", entries)
	}
}

func TestDeleteWithDefaultOptionsGarbageCollectsBlob(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = dbStore.Close() })
	artifact := rawArtifact([]byte("delete durable raw evidence"))
	batch := rawArtifactBatch(artifact)
	batch.Sessions = []usage.Session{{
		ID: "delete-session", SourceID: usage.SourceCodex, NativeID: "delete-native",
		CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: artifact.CapturedAt, EndedAt: artifact.CapturedAt,
	}}
	batch.Events = []usage.Event{{
		ID: "delete-event", SessionID: "delete-session", Type: "raw", At: artifact.CapturedAt,
		CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID,
	}}
	if err := dbStore.Ingest(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := dbStore.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"delete-session"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	path, _ := appdata.UsageBlobPath(artifact.ID)
	assertMissing(t, path)
	if reader, err := NewBlobStore().Open(ctx, artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("default delete left CAS blob readable")
	}
}

func setUsageHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func assertSingleBlob(t *testing.T, id string) {
	t.Helper()
	path, err := appdata.UsageBlobPath(id)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	err = filepath.WalkDir(appdata.UsageBlobsRootPath(), func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			files = append(files, path)
		}
		return err
	})
	if err != nil || len(files) != 1 || files[0] != path {
		t.Fatalf("blob files = %v, err=%v, want [%s]", files, err, path)
	}
}

func writeCompressedFixture(t *testing.T, path string, payload []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	// 与 writeBlobTemp 同级别:该 fixture 靠"重写后同尺寸"构造同 identity 场景,
	// 级别不一致尺寸就对不上。
	zipper, _ := gzip.NewWriterLevel(file, gzip.BestSpeed)
	if _, err := zipper.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func clearArtifactsOnCleanup(t *testing.T, artifacts ...usage.Artifact) {
	t.Helper()
	t.Cleanup(func() { clearPendingArtifacts(artifacts) })
}

var _ BlobStore = NewBlobStore()
