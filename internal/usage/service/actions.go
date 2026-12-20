package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func (service *Service) RunScan(ctx context.Context, request usage.ScanRequest) (ScanSubmission, error) {
	if err := usage.ValidateScanRequest(request); err != nil {
		return ScanSubmission{}, inputError("scan request")
	}
	request.SourceIDs = append([]string(nil), request.SourceIDs...)
	return withMutation(service, ctx, "run usage scan", func(operationContext context.Context) (ScanSubmission, error) {
		result, err := service.scans.Submit(operationContext, request)
		result.Request.SourceIDs = append([]string(nil), result.Request.SourceIDs...)
		return result, err
	})
}

func (service *Service) GetScanStatus(ctx context.Context, queueToken string) (ScanSubmission, error) {
	queueToken = strings.TrimSpace(queueToken)
	if queueToken == "" {
		return ScanSubmission{}, inputError("scan queue token")
	}
	return withQuery(service, ctx, "get usage scan status", func(operationContext context.Context) (ScanSubmission, error) {
		result, err := service.scans.Status(operationContext, queueToken)
		result.Request.SourceIDs = append([]string(nil), result.Request.SourceIDs...)
		return result, err
	})
}

// StopScan 暂停当前扫描;返回是否有扫描被停下。继续扫描 = 再次 RunScan(增量续跑)。
func (service *Service) StopScan(ctx context.Context) (bool, error) {
	return withMutation(service, ctx, "stop usage scan", func(operationContext context.Context) (bool, error) {
		return service.scans.Stop(operationContext)
	})
}

func (service *Service) Export(ctx context.Context, request usage.ExportRequest) (usage.ExportResult, error) {
	normalized, err := normalizeExport(request)
	if err != nil {
		return usage.ExportResult{}, inputError("export request")
	}
	operationContext, cancel := boundedContext(ctx, service.mutationTimeout)
	defer cancel()
	select {
	case service.exportSlot <- struct{}{}:
		defer func() { <-service.exportSlot }()
	case <-operationContext.Done():
		return usage.ExportResult{}, operationContext.Err()
	}
	result, err := service.repository.Export(operationContext, normalized, ExportOptions{MaxBytes: service.maxExportBytes})
	if err == nil && operationContext.Err() != nil {
		err = operationContext.Err()
	}
	if err == nil && (result.Artifact.SizeBytes < 0 || result.Artifact.SizeBytes > service.maxExportBytes) {
		err = fmt.Errorf("export exceeded byte limit")
	}
	if err != nil {
		return usage.ExportResult{}, service.publicError("export usage", err)
	}
	return result, nil
}

func (service *Service) Delete(ctx context.Context, scope usage.DeleteScope) (usage.DeleteResult, error) {
	normalized, err := normalizeDeleteScope(scope)
	if err != nil {
		return usage.DeleteResult{}, inputError("delete request")
	}
	request := usage.DeleteRequest{Scope: normalized}
	return withMutation(service, ctx, "delete usage", func(operationContext context.Context) (usage.DeleteResult, error) {
		return service.repository.Delete(operationContext, request)
	})
}

// RemoveLegacyDatabase 删除已转换的旧用量库,只在用户确认后调用。
func (service *Service) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	return withMutation(service, ctx, "remove legacy usage database", service.repository.RemoveLegacyDatabase)
}

func (service *Service) SetAgentEnabled(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	return withMutation(service, ctx, "set usage agent", func(operationContext context.Context) (usage.AgentControlResult, error) {
		if err := service.agent.SetEnabled(operationContext, enabled); err != nil {
			return usage.AgentControlResult{}, err
		}
		return usage.AgentControlResult{Enabled: enabled, ChangedAt: service.now().UTC()}, nil
	})
}

func (service *Service) SetOTelEnabled(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	return withMutation(service, ctx, "set usage otel", func(operationContext context.Context) (usage.AgentControlResult, error) {
		if err := service.lockSettings(operationContext); err != nil {
			return usage.AgentControlResult{}, err
		}
		defer service.unlockSettings()
		return service.setOTelLocked(operationContext, enabled)
	})
}

func (service *Service) setOTelLocked(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	snapshot, err := service.settings.Load(ctx)
	if err != nil {
		return usage.AgentControlResult{}, err
	}
	current := service.settingsFromSnapshot(snapshot)
	if current.OTelEnabled == enabled {
		if err := service.otel.SetEnabled(ctx, enabled); err != nil {
			return usage.AgentControlResult{}, err
		}
		return usage.AgentControlResult{Enabled: enabled, ChangedAt: service.now().UTC()}, nil
	}
	if err := service.otel.SetEnabled(ctx, enabled); err != nil {
		return usage.AgentControlResult{}, err
	}
	if err := service.persistOTel(ctx, enabled); err != nil {
		if rollbackErr := service.rollbackOTel(ctx, current.OTelEnabled); rollbackErr != nil {
			return usage.AgentControlResult{}, rollbackErr
		}
		return usage.AgentControlResult{}, err
	}
	return usage.AgentControlResult{Enabled: enabled, ChangedAt: service.now().UTC()}, nil
}

func (service *Service) rollbackOTel(parent context.Context, enabled bool) error {
	timeout := service.mutationTimeout
	if timeout > maxRollbackTimeout {
		timeout = maxRollbackTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), timeout)
	defer cancel()
	if err := service.otel.SetEnabled(ctx, enabled); err != nil {
		return errors.Join(ErrOTelRollback, err)
	}
	return nil
}

func (service *Service) persistOTel(ctx context.Context, enabled bool) error {
	for range settingsConflictRetries {
		snapshot, err := service.settings.Load(ctx)
		if err != nil {
			return err
		}
		settings := service.settingsFromSnapshot(snapshot)
		settings.OTelEnabled, settings.UpdatedAt = enabled, service.now().UTC()
		aliases, err := service.applyPricing(ctx, &settings, snapshot.Settings.Pricing.ModelAliases)
		if err != nil {
			return err
		}
		err = service.settings.CompareAndSwap(ctx, snapshot.Revision, withAliases(settings, aliases))
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrSettingsConflict) {
			return err
		}
	}
	return ErrSettingsConflict
}

func (service *Service) CheckPriceCatalogUpdate(ctx context.Context) (usage.CatalogUpdateResult, error) {
	return withMutation(service, ctx, "check usage price catalog", func(operationContext context.Context) (usage.CatalogUpdateResult, error) {
		if err := service.lockSettings(operationContext); err != nil {
			return usage.CatalogUpdateResult{}, err
		}
		defer service.unlockSettings()
		snapshot, err := service.settings.Load(operationContext)
		if err != nil {
			return usage.CatalogUpdateResult{}, err
		}
		aliases := service.settingsFromSnapshot(snapshot).Pricing.ModelAliases
		result, err := service.pricing.Check(operationContext, pricing.CheckInput{Aliases: cloneAliases(aliases), At: service.now().UTC()})
		if err != nil {
			return usage.CatalogUpdateResult{}, err
		}
		return usage.CatalogUpdateResult{CheckedAt: service.now().UTC(), Updated: result.Updated, Version: result.CatalogVersion, Message: safeMessage(result.Message)}, nil
	})
}

func normalizeExport(request usage.ExportRequest) (usage.ExportRequest, error) {
	filter, err := normalizedFilter(request.Filter)
	if err != nil {
		return usage.ExportRequest{}, err
	}
	format := strings.ToLower(strings.TrimSpace(request.Format))
	if format != "json" && format != "csv" {
		return usage.ExportRequest{}, fmt.Errorf("export format must be json or csv")
	}
	request.Filter, request.Format = filter, format
	return request, nil
}

func normalizeDeleteScope(scope usage.DeleteScope) (usage.DeleteScope, error) {
	if len(scope.Identities) == 0 || len(scope.Identities) > maxDeleteItems {
		return usage.DeleteScope{}, fmt.Errorf("delete identities are invalid")
	}
	if !emptyDeleteFilter(scope.Filter) {
		filter, err := normalizedFilter(scope.Filter)
		if err != nil {
			return usage.DeleteScope{}, err
		}
		scope.Filter = filter
	} else {
		scope.Filter = usage.DashboardFilter{}
	}
	scope.Identities = append([]string(nil), scope.Identities...)
	for _, id := range scope.Identities {
		if err := validateIdentity(id); err != nil {
			return usage.DeleteScope{}, err
		}
	}
	return scope, nil
}

func emptyDeleteFilter(filter usage.DashboardFilter) bool {
	return filter.FromUTC.IsZero() && filter.ToUTC.IsZero() &&
		filter.Timezone == "" && filter.PricingMode == "" &&
		len(filter.Tools) == 0 && len(filter.ProvenanceSources) == 0 &&
		len(filter.Models) == 0 && len(filter.Projects) == 0 &&
		len(filter.Devices) == 0 && len(filter.Terminals) == 0 &&
		len(filter.CaptureLevels) == 0
}

func safeMessage(message string) string {
	if unsafeDiagnostic(message) {
		return "price catalog check completed"
	}
	return message
}
