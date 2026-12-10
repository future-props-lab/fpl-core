package assets

import (
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// CanonicalScopedSelectedReference validates shape, not scope authority. Only an
// explicitly registered provider policy should call it. That policy must prove
// every selected original against ScopeID; ResourceID remains the independent
// retention ledger identity. Earlier pins confer no fresh read permission.
func CanonicalScopedSelectedReference(c ReferenceChange, kinds []string) (ReferenceChange, error) {
	scope := c.ScopeID
	if !referenceID.MatchString(scope) {
		return c, fault.New(422, "invalid_reference_scope", "当前素材范围标识无效")
	}
	c.ScopeID = ""
	out, err := CanonicalSelectedReference(c, kinds)
	out.ScopeID = scope
	return out, err
}

// ParseScopedSelectedReference preserves an explicitly declared provider scope.
// Ordinary selected/basic parsers continue rejecting this extension.
func ParseScopedSelectedReference(raw json.RawMessage) (ReferenceChange, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ReferenceChange{}, fault.New(422, "validation_error", "引用请求不是对象")
	}
	var scope string
	if json.Unmarshal(fields["scope_id"], &scope) != nil || !referenceID.MatchString(scope) {
		return ReferenceChange{}, fault.New(422, "invalid_reference_scope", "当前素材范围标识无效")
	}
	delete(fields, "scope_id")
	base, err := json.Marshal(fields)
	if err != nil {
		return ReferenceChange{}, err
	}
	c, err := ParseSelectedReference(base)
	c.ScopeID = scope
	return c, err
}
