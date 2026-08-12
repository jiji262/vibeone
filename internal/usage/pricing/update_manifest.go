package pricing

import (
	"encoding/json"
	"fmt"
	"strings"
)

var releaseManifestJSONFields = keySet("assets")
var releaseAssetJSONFields = keySet("name", "digest", "browser_download_url")

func decodeReleaseManifest(data []byte) (releaseManifest, error) {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return releaseManifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	root, err := jsonObject(data)
	if err != nil {
		return releaseManifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	if err := rejectCaseVariantFields(root, releaseManifestJSONFields); err != nil {
		return releaseManifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	if err := validateReleaseManifestAssets(root); err != nil {
		return releaseManifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	var manifest releaseManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return releaseManifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	return manifest, nil
}

func validateReleaseManifestAssets(root map[string]json.RawMessage) error {
	rawAssets, found := root["assets"]
	if !found {
		return fmt.Errorf("release manifest assets are required")
	}
	var assets []json.RawMessage
	if err := json.Unmarshal(rawAssets, &assets); err != nil {
		return err
	}
	for index, rawAsset := range assets {
		asset, err := jsonObject(rawAsset)
		if err != nil {
			return fmt.Errorf("asset %d: %w", index, err)
		}
		if err := rejectCaseVariantFields(asset, releaseAssetJSONFields); err != nil {
			return fmt.Errorf("asset %d: %w", index, err)
		}
	}
	return nil
}

func jsonObject(data []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("JSON object is required")
	}
	return object, nil
}

func rejectCaseVariantFields(object map[string]json.RawMessage, fields map[string]struct{}) error {
	for key := range object {
		for field := range fields {
			if key != field && strings.EqualFold(key, field) {
				return fmt.Errorf("non-canonical JSON field %q", key)
			}
		}
	}
	return nil
}
