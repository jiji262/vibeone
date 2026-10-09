package usage

import (
	"encoding/json"
	"testing"
)

func TestSettingsCommunityAutoUpdateDefaultsToTrue(t *testing.T) {
	if !DefaultSettings().CommunityPriceAutoUpdate {
		t.Fatal("default settings must auto-update community prices")
	}
	var legacy Settings
	if err := json.Unmarshal([]byte(`{"otelEnabled":true}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if !legacy.CommunityPriceAutoUpdate {
		t.Fatal("旧版设置没有这个字段时必须按默认打开")
	}
	var off Settings
	if err := json.Unmarshal([]byte(`{"communityPriceAutoUpdate":false}`), &off); err != nil || off.CommunityPriceAutoUpdate {
		t.Fatalf("explicit false = %v, %v", off.CommunityPriceAutoUpdate, err)
	}
	if err := json.Unmarshal([]byte(`{"communityPriceAutoUpdate":null}`), &off); err == nil {
		t.Fatal("null communityPriceAutoUpdate accepted")
	}
}

func TestSettingsUpdateCommunityAutoUpdateIsOptional(t *testing.T) {
	base := `"sources":{"claudeCode":{"enabled":true},"codex":{"enabled":true}},"scanIntervalMinutes":30,"backfillDays":90`
	var omitted SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`}`), &omitted); err != nil || omitted.CommunityPriceAutoUpdate != nil {
		t.Fatalf("omitted = %v, %v", omitted.CommunityPriceAutoUpdate, err)
	}
	var off SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`,"communityPriceAutoUpdate":false}`), &off); err != nil ||
		off.CommunityPriceAutoUpdate == nil || *off.CommunityPriceAutoUpdate {
		t.Fatalf("explicit false = %v, %v", off.CommunityPriceAutoUpdate, err)
	}
	var null SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`,"communityPriceAutoUpdate":null}`), &null); err == nil {
		t.Fatal("null communityPriceAutoUpdate accepted in update")
	}
}
