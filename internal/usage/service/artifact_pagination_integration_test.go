package service_test

import (
	"bytes"
	"context"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/runtime"
	"cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

func TestGetArtifactPaginatesRealVerifiedBlob(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	blobs := store.NewBlobStore()
	payload := []byte("0123456789abcdef")
	artifact, err := blobs.Put(ctx, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := runtime.NewArtifactReader(artifactMetadata{artifact: artifact}, blobs)
	if err != nil {
		t.Fatal(err)
	}
	usageService, err := service.New(service.Config{
		Repository: unusedRepository{}, ArtifactReader: reader, SettingsStore: unusedSettings{},
		ScanController: unusedScans{}, PricingUpdater: unusedPricing{}, AgentControl: unusedControl{},
		OTelControl: unusedControl{}, ArtifactReadLimit: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	first := getArtifactPage(t, usageService, artifact.ID, 2)
	second := getArtifactPage(t, usageService, artifact.ID, 6)
	if string(first.Content) != "2345" || string(second.Content) != "6789" {
		t.Fatalf("pages = %q, %q", first.Content, second.Content)
	}
}

func getArtifactPage(t *testing.T, service *service.Service, id string, offset int64) usage.ArtifactContent {
	t.Helper()
	page, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: id, Offset: offset, Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

type artifactMetadata struct{ artifact usage.Artifact }

func (metadata artifactMetadata) GetArtifactMetadata(context.Context, string) (usage.Artifact, error) {
	return metadata.artifact, nil
}

type unusedRepository struct{ service.Repository }
type unusedSettings struct{ service.SettingsStore }
type unusedScans struct{ service.ScanController }
type unusedPricing struct{ service.PricingUpdater }
type unusedControl struct{ service.AgentControl }
