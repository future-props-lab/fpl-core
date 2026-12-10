package retention

import (
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Validate the same immutable receipt on initial preparation and replay. A
// missing descriptor is not permission to overwrite an unknown historical file.
func preparedMetadata(prepared Prepared, receipt assets.ReferenceReceipt) (Prepared, error) {
	invalid := func() (Prepared, error) {
		return prepared, fault.New(503, "retention_unconfirmed", "素材描述或不可用回执未确认")
	}
	if receipt.IntentID == "" || receipt.State != "prepared" || prepared.IntentID != "" && prepared.IntentID != receipt.IntentID {
		return invalid()
	}
	prepared.IntentID = receipt.IntentID
	unavailable := []string{}
	if prepared.Change.CarriedAssets != nil {
		if receipt.UnavailableAssets == nil || *receipt.UnavailableAssets == nil {
			return invalid()
		}
		carried := make(map[string]bool, len(*prepared.Change.CarriedAssets))
		for _, id := range *prepared.Change.CarriedAssets {
			carried[id] = true
		}
		seen := map[string]bool{}
		for _, id := range *receipt.UnavailableAssets {
			if seen[id] || !carried[id] {
				return invalid()
			}
			seen[id] = true
			unavailable = append(unavailable, id)
		}
		slices.Sort(unavailable)
	}
	prepared.UnavailableAssets = unavailable
	if prepared.Change.MetadataAssets == nil {
		return prepared, nil
	}
	if receipt.Metadata == nil || *receipt.Metadata == nil {
		return invalid()
	}
	unavailableSet := make(map[string]bool, len(unavailable))
	for _, id := range unavailable {
		unavailableSet[id] = true
	}
	wanted := []string{}
	for _, id := range *prepared.Change.MetadataAssets {
		if !unavailableSet[id] {
			wanted = append(wanted, id)
		}
	}
	if len(wanted) != len(*receipt.Metadata) {
		return invalid()
	}
	descriptions := slices.Clone(*receipt.Metadata)
	if descriptions == nil {
		descriptions = []assets.Description{}
	}
	for i, description := range descriptions {
		if description.ID != wanted[i] {
			return invalid()
		}
	}
	prepared.Metadata = &descriptions
	return prepared, nil
}
