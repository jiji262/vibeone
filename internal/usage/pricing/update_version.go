package pricing

import (
	"bytes"
	"fmt"
)

func shouldInstallCatalog(storage catalogTransactionBackend, candidate catalogCandidate) (catalogInstallDecision, error) {
	installedBytes, found, err := storage.Read(maxCatalogBytes)
	if err != nil {
		return catalogInstallUnchanged, err
	}
	if !found {
		return catalogInstallNoReplace, nil
	}
	if bytes.Equal(installedBytes, candidate.payload) {
		return catalogInstallUnchanged, nil
	}
	installed, err := ParseCatalog(installedBytes)
	if err != nil {
		return catalogInstallReplace, nil
	}
	if candidate.catalog.Version < installed.Version {
		return catalogInstallUnchanged, fmt.Errorf(
			"price catalog rollback from %s to %s rejected", installed.Version, candidate.catalog.Version,
		)
	}
	if candidate.catalog.Version == installed.Version {
		return catalogInstallUnchanged, fmt.Errorf("price catalog version %s is immutable", candidate.catalog.Version)
	}
	return catalogInstallReplace, nil
}
