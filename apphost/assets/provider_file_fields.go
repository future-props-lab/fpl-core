package assets

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"unicode/utf8"
)

const maxProviderFieldBytes = 64 << 10

var commonChangeFields = []string{"request_id", "resource_kind", "resource_id", "scope_id", "expected_resource_revision", "asset_ids", "carried_asset_ids", "metadata_asset_ids", "galgame_file_mutation", "galgame_project_removal"}
var commonReceiptFields = []string{"intent_id", "state", "revision", "resource_revision", "unavailable_asset_ids", "metadata", "galgame_file_mutation", "galgame_project_removal"}

// ProviderFields are flattened into the original protocol, never a new wrapper.
// Only an explicitly registered file policy may admit them. A canonical copy
// owns its byte slices independently of the caller.
func cloneProviderFields(fields map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	if len(fields) > 16 {
		return nil, referenceError("reference_policy_required", "提供方变更扩展超限")
	}
	out := make(map[string]json.RawMessage, len(fields))
	size := 0
	for key, raw := range fields {
		size += len(key) + len(raw)
		if !referenceID.MatchString(key) || len(key) > 80 || slices.Contains(commonChangeFields, key) || slices.Contains(commonReceiptFields, key) || size > maxProviderFieldBytes || !utf8.Valid(raw) || !json.Valid(raw) || !providerFieldDepth(raw) {
			return nil, referenceError("reference_policy_required", "提供方变更扩展无效")
		}
		// File extensions are typed objects. Null is not a recognized file command.
		if value := bytes.TrimSpace(raw); len(value) == 0 || value[0] != '{' {
			return nil, referenceError("reference_policy_required", "提供方变更扩展必须为对象")
		}
		out[key] = bytes.Clone(raw)
	}
	return out, nil
}
func mergeProviderFields(base []byte, fields map[string]json.RawMessage) ([]byte, error) {
	if len(fields) == 0 {
		return base, nil
	}
	cloned, e := cloneProviderFields(fields)
	if e != nil {
		return nil, e
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(base, &object) != nil {
		return nil, referenceError("reference_policy_required", "提供方变更格式无效")
	}
	for key, value := range cloned {
		if _, exists := object[key]; exists {
			return nil, referenceError("reference_policy_required", "提供方变更字段冲突")
		}
		object[key] = value
	}
	return json.Marshal(object)
}
func (c ReferenceChange) MarshalJSON() ([]byte, error) {
	type plain ReferenceChange
	raw, e := json.Marshal(plain(c))
	if e != nil {
		return nil, e
	}
	return mergeProviderFields(raw, c.ProviderFields)
}
func (r ReferenceReceipt) MarshalJSON() ([]byte, error) {
	type plain ReferenceReceipt
	raw, e := json.Marshal(plain(r))
	if e != nil {
		return nil, e
	}
	return mergeProviderFields(raw, r.ProviderFields)
}
func (r *ReferenceReceipt) UnmarshalJSON(raw []byte) error {
	type plain ReferenceReceipt
	var value plain
	if e := json.Unmarshal(raw, &value); e != nil {
		return e
	}
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(raw, &fields); e != nil {
		return e
	}
	for _, key := range commonReceiptFields {
		delete(fields, key)
	}
	cloned, e := cloneProviderFields(fields)
	if e != nil {
		return e
	}
	value.ProviderFields = cloned
	*r = ReferenceReceipt(value)
	return nil
}

// ParseProviderFileReference admits only the provider's explicit extension keys.
// It does not decide project scope, render identities or provider field types.
func ParseProviderFileReference(raw json.RawMessage, allowedFields []string) (ReferenceChange, error) {
	if len(allowedFields) == 0 || len(allowedFields) > 16 {
		return ReferenceChange{}, referenceError("reference_policy_required", "扩展策略未声明")
	}
	seen := map[string]bool{}
	for _, key := range allowedFields {
		if seen[key] || !referenceID.MatchString(key) || len(key) > 80 || slices.Contains(commonChangeFields, key) || slices.Contains(commonReceiptFields, key) {
			return ReferenceChange{}, referenceError("reference_policy_required", "扩展策略字段冲突")
		}
		seen[key] = true
	}
	var fields map[string]json.RawMessage
	if len(raw) > maxProviderFieldBytes+4096 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ReferenceChange{}, referenceError("reference_policy_required", "提供方变更格式无效")
	}
	var c ReferenceChange
	if e := json.Unmarshal(raw, &c); e != nil {
		return c, e
	}
	ext := map[string]json.RawMessage{}
	for key, value := range fields {
		if slices.Contains(commonChangeFields, key) {
			continue
		}
		if !slices.Contains(allowedFields, key) {
			return c, referenceError("reference_policy_required", "未知的提供方变更扩展")
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		ext[key] = value
	}
	var e error
	c.ProviderFields, e = cloneProviderFields(ext)
	return c, e
}
func CanonicalProviderFileReference(c ReferenceChange, allowedFields []string) (ReferenceChange, error) {
	fields, e := cloneProviderFields(c.ProviderFields)
	if e != nil {
		return c, e
	}
	if len(fields) == 0 || c.Expected < 0 || len(c.Assets) != 0 {
		return c, referenceError("reference_policy_required", "文件变更必须声明原属范围")
	}
	for key := range fields {
		if !slices.Contains(allowedFields, key) {
			return c, referenceError("reference_policy_required", "未知的提供方变更扩展")
		}
	}
	c.ProviderFields = nil
	c, e = CanonicalBasicReference(c, []string{"file-name", "file-removal"})
	c.ProviderFields = fields
	return c, e
}

// Source change_digest uses model_dump(exclude_none=True), recursively for
// provider-owned object fields; prepared receipts use model_dump() and keep null.
// Legacy fields intentionally stay on their exact existing digest path.
func providerDigestValue(c ReferenceChange) (any, error) {
	if len(c.ProviderFields) == 0 {
		return c, nil
	}
	raw, e := json.Marshal(c)
	if e != nil {
		return nil, e
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var fields map[string]any
	if e = decoder.Decode(&fields); e != nil {
		return nil, e
	}
	var withoutNull func(any) any
	withoutNull = func(value any) any {
		switch v := value.(type) {
		case map[string]any:
			for k, item := range v {
				if item == nil {
					delete(v, k)
				} else {
					v[k] = withoutNull(item)
				}
			}
		case []any:
			for i, item := range v {
				v[i] = withoutNull(item)
			}
		}
		return value
	}
	for key := range c.ProviderFields {
		fields[key] = withoutNull(fields[key])
	}
	return fields, nil
}
func providerFileKind(kind string) bool { return kind == "file-name" || kind == "file-removal" }

func providerFieldDepth(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	depth := 0
	for {
		v, e := d.Token()
		if e == io.EOF {
			return depth == 0
		}
		if e != nil {
			return false
		}
		if delim, ok := v.(json.Delim); ok {
			switch delim {
			case '{', '[':
				depth++
				if depth > 32 {
					return false
				}
			case '}', ']':
				depth--
			}
		}
	}
}
