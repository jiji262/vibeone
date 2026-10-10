package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

type fakeCommunityPrices struct {
	result   usage.CommunityPriceUpdateResult
	err      error
	deadline bool
}

func (fake *fakeCommunityPrices) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	_, fake.deadline = ctx.Deadline()
	return fake.result, fake.err
}

func TestUpdateCommunityPricesDelegatesWithMutationBudget(t *testing.T) {
	config := testServiceConfig()
	local := time.Date(2026, 10, 9, 16, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	fake := &fakeCommunityPrices{result: usage.CommunityPriceUpdateResult{CheckedAt: local, Updated: true,
		Version: "litellm:0123456789ab", Entries: 321}}
	config.CommunityPrices = fake
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != 321 || result.CheckedAt.Location() != time.UTC || !fake.deadline {
		t.Fatalf("result = %#v err=%v deadline=%v", result, err, fake.deadline)
	}
}

// 三句公开文案原样到达界面;其他原因仍然只报操作名(真实原因走 OnError 写日志)。
func TestUpdateCommunityPricesPassesPublicFailuresThrough(t *testing.T) {
	for _, public := range []error{ErrCommunityPricesUnreachable, ErrCommunityPricesRejected, ErrCommunityPricesBusy} {
		config := testServiceConfig()
		config.CommunityPrices = &fakeCommunityPrices{err: public}
		service, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.UpdateCommunityPrices(context.Background()); err != public {
			t.Fatalf("public failure = %v, want %v", err, public)
		}
	}
	config := testServiceConfig()
	config.CommunityPrices = &fakeCommunityPrices{err: errors.New("disk full")}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateCommunityPrices(context.Background()); err == nil ||
		err.Error() != "update community prices failed" {
		t.Fatalf("internal failure = %v", err)
	}
}

func TestUpdateCommunityPricesWithoutOwnerFails(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateCommunityPrices(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "update community prices failed") {
		t.Fatalf("missing owner err = %v", err)
	}
}
