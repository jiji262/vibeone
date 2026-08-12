//go:build !windows

package legacy

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestDiscoverRejectsFIFOWIthoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		candidates, err := New(path).Discover(context.Background(), usage.DefaultSettings())
		if err != nil || len(candidates) != 0 {
			t.Errorf("FIFO candidates/error = %#v/%v", candidates, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		_ = os.Remove(path)
		t.Fatal("FIFO discovery blocked")
	}
}
