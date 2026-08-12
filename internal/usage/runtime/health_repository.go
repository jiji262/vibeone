package runtime

import (
	"context"
	"errors"
	"strings"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
	"github.com/google/uuid"
)

// HealthStore reads persisted collector health and data-gap facts.
type HealthStore interface {
	GetHealth(context.Context) (usage.Health, error)
}

// HealthRepository decorates persisted health with local runtime state.
type HealthRepository struct {
	store   HealthStore
	runtime *RuntimeHealth
}

func NewHealthRepository(store HealthStore, runtimeHealth *RuntimeHealth) (*HealthRepository, error) {
	if store == nil || runtimeHealth == nil {
		return nil, errors.New("usage health repository dependencies are required")
	}
	return &HealthRepository{store: store, runtime: runtimeHealth}, nil
}

func (repository *HealthRepository) GetHealth(ctx context.Context) (usage.Health, error) {
	if err := contextError(ctx); err != nil {
		return usage.Health{}, err
	}
	health, err := repository.store.GetHealth(ctx)
	if err != nil {
		return usage.Health{}, err
	}
	health = sanitizeRuntimeHealth(health)
	health.Agent = repository.runtime.Project(health.Agent)
	return sanitizeRuntimeProjection(health), nil
}

// HealthDecoratedRepository preserves all repository operations and replaces
// only persisted health with its runtime-projected form.
type HealthDecoratedRepository struct {
	usageService.Repository
	health *HealthRepository
}

func NewHealthDecoratedRepository(repository usageService.Repository, runtimeHealth *RuntimeHealth) (*HealthDecoratedRepository, error) {
	if repository == nil {
		return nil, errors.New("usage repository is required")
	}
	health, err := NewHealthRepository(repository, runtimeHealth)
	if err != nil {
		return nil, err
	}
	return &HealthDecoratedRepository{Repository: repository, health: health}, nil
}

func (repository *HealthDecoratedRepository) GetHealth(ctx context.Context) (usage.Health, error) {
	return repository.health.GetHealth(ctx)
}

func sanitizeRuntimeHealth(health usage.Health) usage.Health {
	health.ID = safeRuntimeIdentifier(health.ID)
	health.Action = safeRuntimeAction(health.Action)
	health.Agent.ID = safeRuntimeIdentifier(health.Agent.ID)
	health.Sources = append([]usage.SourceHealth(nil), health.Sources...)
	health.Gaps = append([]usage.DataGap(nil), health.Gaps...)
	if health.Agent.LastError != "" {
		health.Agent.LastError = "usage agent error"
	}
	health.Agent.Action = safeRuntimeAction(health.Agent.Action)
	for index := range health.Sources {
		health.Sources[index].ID = safeRuntimeIdentifier(health.Sources[index].ID)
		health.Sources[index].SourceID = safeRuntimeIdentifier(health.Sources[index].SourceID)
		if health.Sources[index].LastError != "" {
			health.Sources[index].LastError = "usage source error"
		}
		health.Sources[index].Action = safeRuntimeAction(health.Sources[index].Action)
	}
	for index := range health.Gaps {
		health.Gaps[index].ID = safeRuntimeIdentifier(health.Gaps[index].ID)
		health.Gaps[index].SourceID = safeRuntimeIdentifier(health.Gaps[index].SourceID)
		health.Gaps[index].Reason = safeRuntimeReason(health.Gaps[index].Reason)
		health.Gaps[index].Action = safeRuntimeAction(health.Gaps[index].Action)
	}
	return health
}

func sanitizeRuntimeProjection(health usage.Health) usage.Health {
	health.Agent.ProducerID = safeProducerID(health.Agent.ProducerID)
	for index := range health.Sources {
		health.Sources[index].ProducerID = safeProducerID(health.Sources[index].ProducerID)
	}
	for index := range health.Gaps {
		health.Gaps[index].ProducerID = safeProducerID(health.Gaps[index].ProducerID)
	}
	if unsafeRuntimeDiagnostic(health.Agent.OverlayCursor) {
		health.Agent.OverlayCursor = ""
	}
	if unsafeRuntimeDiagnostic(health.Agent.RawCursor) {
		health.Agent.RawCursor = ""
	}
	if health.Agent.LastError != "" && !safeRuntimeCode(health.Agent.LastError) {
		health.Agent.LastError = "usage runtime error"
		health.Agent.Recoverable = true
		health.Agent.Action = "retry local usage runtime"
	}
	return health
}

func safeProducerID(value string) string {
	if _, err := uuid.Parse(value); err == nil || safeRuntimeCode(value) {
		return value
	}
	return ""
}

func safeRuntimeCode(value string) bool {
	if len(value) > 128 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '_' && character != '-' {
			return false
		}
	}
	return value != ""
}

func safeRuntimeIdentifier(value string) string {
	if unsafeRuntimeDiagnostic(value) {
		return ""
	}
	return value
}

func safeRuntimeAction(value string) string {
	if unsafeRuntimeDiagnostic(value) {
		return "check local usage settings"
	}
	return value
}

func safeRuntimeReason(value string) string {
	if unsafeRuntimeDiagnostic(value) {
		return "usage data gap"
	}
	return value
}

func unsafeRuntimeDiagnostic(value string) bool {
	return len(value) > 512 || strings.ContainsAny(value, ":\\/\r\n{}") ||
		strings.Contains(strings.ToLower(value), "authorization")
}

var _ HealthStore = (*store.Store)(nil)
var _ usageService.Repository = (*HealthDecoratedRepository)(nil)
