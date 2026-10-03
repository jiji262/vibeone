package app

import (
	"reflect"
	"strings"
	"testing"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
)

func TestLoadProductionSourceTokensUsesOneMaster(t *testing.T) {
	master, err := otel.GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	want, err := otel.DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	loadCalls, deriveCalls := 0, 0
	got, err := loadProductionSourceTokensWith(func() (string, error) {
		loadCalls++
		return master, nil
	}, func(value string) (map[overlay.Source]string, error) {
		deriveCalls++
		if value != master {
			t.Fatalf("derived a different master token")
		}
		return otel.DeriveSourceTokens(value)
	})
	if err != nil || loadCalls != 1 || deriveCalls != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens=%v load=%d derive=%d error=%v", tokenShape(got), loadCalls, deriveCalls, err)
	}
}

func TestDesktopUsageFailureMessagesDoNotExposeTokens(t *testing.T) {
	master, err := otel.GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := otel.DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{master, tokens[overlay.Claude], tokens[overlay.Codex]}
	messages := []string{desktopUsagePrepareFailureMessage, desktopUsageReconcileFailureMessage,
		desktopUsageBindFailureMessage, desktopUsageCaptureFailureMessage, desktopUsageShutdownFailureMessage,
		desktopUsageOTelDegradedMessage}
	for _, message := range messages {
		for _, secret := range secrets {
			if strings.Contains(message, secret) {
				t.Fatalf("usage log exposes a source credential: %q", message)
			}
		}
	}
}

func tokenShape(tokens map[overlay.Source]string) map[overlay.Source]int {
	shape := make(map[overlay.Source]int, len(tokens))
	for source, token := range tokens {
		shape[source] = len(token)
	}
	return shape
}
