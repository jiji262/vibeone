package service

import (
	"context"
	"testing"

	"cursor/internal/usage"
)

func TestUpdateSettingsAppliesCommunityAutoUpdateOnlyWhenPresent(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	off := false
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 30,
		BackfillDays: 90, CommunityPriceAutoUpdate: &off}
	settings, err := service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("explicit off = %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
	update.CommunityPriceAutoUpdate = nil
	settings, err = service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("omitted field must keep the saved value: %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
}
