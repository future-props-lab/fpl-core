package assets

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ReferencePolicy belongs to a provider. Core supplies the pin/outcome
// transaction but does not decide its resource kinds or project asset scope.
type ReferencePolicy interface {
	ResourceKinds() []string
	Canonical(ReferenceChange) (ReferenceChange, error)
	Parse(json.RawMessage) (ReferenceChange, error)
	ValidateAsset(ReferenceChange, Asset) error
}
type PolicyDeclaration struct {
	Service string
	Policy  ReferencePolicy
}

func (s *Store) canonicalReference(service string, change ReferenceChange) (ReferenceChange, error) {
	if p := s.policies[service]; p != nil {
		if len(change.ProviderFields) > 0 {
			if _, ok := p.(FileMutationPolicy); !ok || !providerFileKind(change.Kind) {
				return change, referenceError("reference_policy_required", "提供方文件策略不可用")
			}
		}
		fields, e := cloneProviderFields(change.ProviderFields)
		if e != nil {
			return change, e
		}
		change.ProviderFields = fields
		canonical, e := p.Canonical(change)
		if e != nil {
			return canonical, e
		}
		if len(canonical.ProviderFields) > 0 {
			if _, ok := p.(FileMutationPolicy); !ok || !providerFileKind(canonical.Kind) {
				return canonical, referenceError("reference_policy_required", "提供方文件策略不可用")
			}
		}
		canonical.ProviderFields, e = cloneProviderFields(canonical.ProviderFields)
		return canonical, e
	}
	return change.Canonical(service)
}

// CanonicalBasicReference validates common protocol fields. Provider code owns
// allowedKinds; extensions must use their provider's own parser and policy.
func CanonicalBasicReference(change ReferenceChange, allowedKinds []string) (ReferenceChange, error) {
	if change.ScopeID != "" {
		return change, fault.New(422, "reference_policy_required", "独立保留身份需要提供方明确的范围策略")
	}
	if len(change.ProviderFields) > 0 || !referenceID.MatchString(change.RequestID) || !referenceID.MatchString(change.ResourceID) || change.Expected < -1 || len(change.Assets) > 10000 || !slices.Contains(allowedKinds, change.Kind) || change.MetadataAssets != nil || change.CarriedAssets != nil || change.FileMutation != nil || change.ProjectRemoval != nil {
		return change, fault.New(422, "invalid_reference_kind", "引用变更的资源范围无效")
	}
	change.Assets = slices.Clone(change.Assets)
	if change.Assets == nil {
		change.Assets = []string{}
	}
	slices.Sort(change.Assets)
	for i, id := range change.Assets {
		if !referenceID.MatchString(id) || (i > 0 && change.Assets[i-1] == id) {
			return change, fault.New(422, "validation_error", "素材标识无效或重复")
		}
	}
	return change, nil
}
func ParseBasicReference(raw json.RawMessage) (ReferenceChange, error) {
	return ParseReferenceChange("", raw)
}

func validatePolicies(declarations []PolicyDeclaration) (map[string]ReferencePolicy, error) {
	out := map[string]ReferencePolicy{}
	for _, d := range declarations {
		if !referenceID.MatchString(d.Service) || d.Policy == nil || out[d.Service] != nil || libraryKinds[d.Service] != nil || d.Service == "galgame" {
			return nil, fmt.Errorf("引用策略归属无效或重复")
		}
		out[d.Service] = d.Policy
	}
	return out, nil
}
