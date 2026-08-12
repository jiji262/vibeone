//go:build darwin

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// launchd refuses to bootstrap a definition whose path does not end in .plist:
//
//	$ launchctl bootstrap gui/501 ~/Library/LaunchAgents/.usage-agent-<hex>.tmp
//	Bootstrap failed: 5: Input/output error
//
// The identical payload under a .plist name bootstraps with exit 0, so the
// staged pre-commit candidate must carry the extension. Every darwin installer
// test injects a fake launchctl, which is why this never surfaced in CI.
func TestDarwinStagedCandidateKeepsPlistExtensionForLaunchd(t *testing.T) {
	home := darwinTestHome(t)
	registration := darwinRegistration{home: home, name: MacLaunchAgentFilename,
		path: filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)}
	candidate, err := stageDarwinRegistration(registration, []byte("<plist/>"))
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.close()
	if filepath.Ext(candidate.path) != ".plist" {
		t.Fatalf("staged candidate path = %q, want a .plist extension", candidate.path)
	}
	if !strings.HasPrefix(filepath.Base(candidate.path), ".") {
		t.Fatalf("staged candidate %q must stay hidden so a crash leftover is not auto-loaded",
			candidate.path)
	}
	if _, err := os.Stat(candidate.path); err != nil {
		t.Fatalf("staged candidate is not readable at its bootstrap path: %v", err)
	}
}
