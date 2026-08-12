//go:build !windows

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOriginalExporterAcceptsPublic0644CAAndCertButRejects0644PrivateKey(t *testing.T) {
	root := t.TempDir()
	ca := writeTLSModeFixture(t, root, tlsModeFixture{"ca.pem", "PUBLIC_CA", 0o644})
	cert := writeTLSModeFixture(t, root, tlsModeFixture{"client.pem", "PUBLIC_CERT", 0o644})
	key := writeTLSModeFixture(t, root, tlsModeFixture{"client.key", "PRIVATE_KEY", 0o600})
	files := originalTLSFiles{ca: ca, cert: cert, key: key}

	snapshot, err := loadOriginalTLS(context.Background(), files)
	if err != nil {
		t.Fatalf("public CA/cert rejected: %v", err)
	}
	if string(snapshot.CABundle) != "PUBLIC_CA" || string(snapshot.ClientCert) != "PUBLIC_CERT" {
		t.Fatalf("TLS snapshot = %#v", snapshot)
	}
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = loadOriginalTLS(context.Background(), files)
	if err == nil || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "PRIVATE_KEY") {
		t.Fatalf("public private key error = %v", err)
	}
}

func TestOriginalExporterRejectsPublicWritableCAAndCert(t *testing.T) {
	root := t.TempDir()
	key := writeTLSModeFixture(t, root, tlsModeFixture{"client.key", "PRIVATE_KEY", 0o600})
	for _, test := range []struct {
		name  string
		files originalTLSFiles
	}{
		{"CA", originalTLSFiles{ca: writeTLSModeFixture(t, root, tlsModeFixture{"ca.pem", "PUBLIC_CA", 0o666})}},
		{"cert", originalTLSFiles{cert: writeTLSModeFixture(t, root, tlsModeFixture{"client.pem", "PUBLIC_CERT", 0o666}), key: key}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := loadOriginalTLS(context.Background(), test.files)
			if err == nil || strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "PUBLIC_") {
				t.Fatalf("public writable material error = %v", err)
			}
		})
	}
}

type tlsModeFixture struct {
	name, content string
	mode          os.FileMode
}

func writeTLSModeFixture(t *testing.T, root string, fixture tlsModeFixture) string {
	t.Helper()
	path := filepath.Join(root, fixture.name)
	if err := os.WriteFile(path, []byte(fixture.content), fixture.mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, fixture.mode); err != nil {
		t.Fatal(err)
	}
	return path
}
