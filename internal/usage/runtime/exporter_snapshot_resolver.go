package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage/otel"
)

type exporterSnapshotLoader interface {
	Load(context.Context, otel.ExporterSnapshotID) (otel.OriginalExporterSnapshot, error)
}

type ExporterSnapshotResolverConfig struct {
	Catalog        exporterSnapshotLoader
	Appender       otel.FanoutAppender
	LocalTokens    []string
	LocalEndpoints []string
}

// ExporterSnapshotResolver rebuilds immutable historical planners from the owner-only catalog.
type ExporterSnapshotResolver struct {
	catalog   exporterSnapshotLoader
	appender  otel.FanoutAppender
	tokens    []string
	endpoints []string
}

func NewExporterSnapshotResolver(config ExporterSnapshotResolverConfig) (*ExporterSnapshotResolver, error) {
	if config.Catalog == nil || config.Appender == nil {
		return nil, errors.New("exporter snapshot resolver requires catalog and appender")
	}
	return &ExporterSnapshotResolver{catalog: config.Catalog, appender: config.Appender,
		tokens:    append([]string(nil), config.LocalTokens...),
		endpoints: append([]string(nil), config.LocalEndpoints...)}, nil
}

func (resolver *ExporterSnapshotResolver) Resolve(
	ctx context.Context, value string,
) (SnapshotPlanner, SnapshotRelease, error) {
	id, err := otel.ParseExporterSnapshotID(value)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := resolver.catalog.Load(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	planner := otel.NewFanoutPlanner(snapshot, resolver.appender, otel.FanoutPlannerOptions{
		SnapshotID: id, LocalTokens: resolver.tokens, LocalEndpoints: resolver.endpoints,
	})
	return planner, nil, nil
}

var _ SnapshotResolver = (*ExporterSnapshotResolver)(nil)
