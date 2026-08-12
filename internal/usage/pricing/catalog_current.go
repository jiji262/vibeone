package pricing

import (
	"context"
	"fmt"
)

// CurrentCatalog securely loads the installed catalog or the embedded fallback.
func (updater *Updater) CurrentCatalog(ctx context.Context) (Catalog, error) {
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	payload, exists, err := updater.storage.Read(maxCatalogBytes)
	if err != nil {
		return Catalog{}, fmt.Errorf("read current price catalog: %w", err)
	}
	if !exists {
		return LoadEmbedded()
	}
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	catalog, err := ParseCatalog(payload)
	if err != nil {
		return Catalog{}, fmt.Errorf("parse installed price catalog: %w", err)
	}
	return catalog, nil
}
