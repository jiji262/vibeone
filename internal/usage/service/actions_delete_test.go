package service

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestDeleteAcceptsCanonicalIdentitiesWithoutPresentationFilter(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	var received usage.DeleteRequest
	repo.deleteFn = func(_ context.Context, request usage.DeleteRequest) (usage.DeleteResult, error) {
		received = request
		return usage.DeleteResult{RequestsDeleted: 1}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.Delete(context.Background(), usage.DeleteScope{Identities: []string{"request:r1"}})

	if err != nil || result.RequestsDeleted != 1 {
		t.Fatalf("delete=%#v err=%v", result, err)
	}
	if len(received.Scope.Identities) != 1 || received.Scope.Identities[0] != "request:r1" {
		t.Fatalf("repository request = %#v", received)
	}
	if !reflect.DeepEqual(received.Scope.Filter, usage.DashboardFilter{}) {
		t.Fatalf("zero presentation filter changed to %#v", received.Scope.Filter)
	}
}

func TestDeleteNormalizesOptionalPresentationFilter(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	var received usage.DeleteRequest
	repo.deleteFn = func(_ context.Context, request usage.DeleteRequest) (usage.DeleteResult, error) {
		received = request
		return usage.DeleteResult{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	offset := time.FixedZone("fixture", 8*60*60)
	filter := usage.DashboardFilter{
		FromUTC:  time.Date(2026, 8, 9, 8, 0, 0, 0, offset),
		ToUTC:    time.Date(2026, 8, 10, 8, 0, 0, 0, offset),
		Timezone: "Asia/Shanghai",
		Models:   []string{"model-a"},
	}

	if _, err := service.Delete(context.Background(), usage.DeleteScope{Identities: []string{"session:s1"}, Filter: filter}); err != nil {
		t.Fatal(err)
	}
	if received.Scope.Filter.FromUTC.Location() != time.UTC || received.Scope.Filter.ToUTC.Location() != time.UTC {
		t.Fatalf("filter bounds were not normalized: %#v", received.Scope.Filter)
	}
	if received.Scope.Filter.PricingMode != usage.PricingModeSnapshot {
		t.Fatalf("pricing mode = %q", received.Scope.Filter.PricingMode)
	}
	filter.Models[0] = "changed"
	if received.Scope.Filter.Models[0] != "model-a" {
		t.Fatalf("repository filter aliases caller: %#v", received.Scope.Filter.Models)
	}
}

func TestDeleteRejectsInvalidCanonicalIdentitiesBeforeRepository(t *testing.T) {
	tests := map[string][]string{
		"empty":    {},
		"blank":    {" "},
		"control":  {"request:r1\n"},
		"too long": {strings.Repeat("x", maxIdentityLength+1)},
		"too many": make([]string, maxDeleteItems+1),
	}
	for name, identities := range tests {
		t.Run(name, func(t *testing.T) {
			config := testServiceConfig()
			calls := 0
			config.Repository.(*fakeRepository).deleteFn = func(context.Context, usage.DeleteRequest) (usage.DeleteResult, error) {
				calls++
				return usage.DeleteResult{}, nil
			}
			service, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Delete(context.Background(), usage.DeleteScope{Identities: identities}); err == nil {
				t.Fatal("expected invalid delete scope to be rejected")
			}
			if calls != 0 {
				t.Fatalf("repository calls = %d", calls)
			}
		})
	}
}

func TestDeleteRejectsInvalidOptionalPresentationFilter(t *testing.T) {
	config := testServiceConfig()
	calls := 0
	config.Repository.(*fakeRepository).deleteFn = func(context.Context, usage.DeleteRequest) (usage.DeleteResult, error) {
		calls++
		return usage.DeleteResult{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	filter := testFilter()
	filter.Timezone = "not/a-timezone"

	if _, err := service.Delete(context.Background(), usage.DeleteScope{Identities: []string{"request:r1"}, Filter: filter}); err == nil {
		t.Fatal("expected invalid presentation filter to be rejected")
	}
	if calls != 0 {
		t.Fatalf("repository calls = %d", calls)
	}
}
