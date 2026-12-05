package assets

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ReferenceFacts is a transaction-bound view of the Assets component's own
// placement and pin ledgers. The provider chooses how those facts grant scope;
// no database handle, source-document schema or other provider state escapes.
type ReferenceFacts interface {
	LinkedLibraryFile(context.Context, string, string) (bool, error)
	InheritedFile(context.Context, string) (bool, error)
}
type SelectedReferencePolicy interface {
	ValidateSelectedAsset(context.Context, ReferenceFacts, ReferenceChange, Asset) error
	CarryUnavailable(ReferenceChange, string, error) bool
}

// CanonicalSelectedReference handles common protocol shape only. Metadata and
// carried files are explicit, duplicate-free subsets; business scope is not
// inferred from a service name or the requested resource kind.
func CanonicalSelectedReference(change ReferenceChange, kinds []string) (ReferenceChange, error) {
	metadata, carried := change.MetadataAssets, change.CarriedAssets
	change.MetadataAssets, change.CarriedAssets = nil, nil
	var err error
	change, err = CanonicalBasicReference(change, kinds)
	if err != nil {
		return change, err
	}
	allowed := make(map[string]bool, len(change.Assets))
	for _, id := range change.Assets {
		allowed[id] = true
	}
	canonical := func(input *[]string) (*[]string, error) {
		if input == nil {
			return nil, nil
		}
		values := slices.Clone(*input)
		if values == nil {
			values = []string{}
		}
		if len(values) > 10000 {
			return nil, fault.New(422, "validation_error", "素材子集过多")
		}
		slices.Sort(values)
		for i, id := range values {
			if !allowed[id] || i > 0 && values[i-1] == id {
				return nil, fault.New(422, "validation_error", "素材子集无效或重复")
			}
		}
		return &values, nil
	}
	change.MetadataAssets, err = canonical(metadata)
	if err != nil {
		return change, err
	}
	change.CarriedAssets, err = canonical(carried)
	return change, err
}
func ParseSelectedReference(raw json.RawMessage) (ReferenceChange, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ReferenceChange{}, fault.New(422, "validation_error", "引用请求不是对象")
	}
	for name, value := range fields {
		if !slices.Contains([]string{"request_id", "resource_kind", "resource_id", "expected_resource_revision", "asset_ids", "metadata_asset_ids", "carried_asset_ids"}, name) && string(value) != "null" {
			return ReferenceChange{}, fault.New(409, "reference_policy_required", "原引用命令需要其所属策略")
		}
	}
	var change ReferenceChange
	err := json.Unmarshal(raw, &change)
	return change, err
}
