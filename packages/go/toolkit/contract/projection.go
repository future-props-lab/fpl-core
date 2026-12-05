package contract

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Project normalizes and validates an embedded declaration, then applies its
// explicit wire omission rules. Free JSON remains untouched. Provider semantic
// validation must still run in the application before publishing business data.
func (b *Bundle) Project(name string, raw []byte) (json.RawMessage, error) {
	return b.projectWire(name, raw, false)
}

// ProjectNonNull omits null declared model fields after normalization and
// validation. Free JSON dictionary entries remain unchanged, matching model
// serializers that exclude None without rewriting user dictionaries.
func (b *Bundle) ProjectNonNull(name string, raw []byte) (json.RawMessage, error) {
	return b.projectWire(name, raw, true)
}
func (b *Bundle) projectWire(name string, raw []byte, excludeNull bool) (json.RawMessage, error) {
	normalized, err := b.Normalize(name, raw)
	if err != nil {
		return nil, err
	}
	value, err := decode(normalized)
	if err != nil {
		return nil, invalid()
	}
	pointer := "#/$defs/" + escape(name)
	node, err := b.node(pointer)
	if err != nil {
		return nil, err
	}
	value, err = b.project(node, pointer, value, 0, excludeNull)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (b *Bundle) project(raw any, pointer string, value any, depth int, excludeNull bool) (any, error) {
	if depth > 128 {
		return nil, invalid()
	}
	schema, ok := raw.(map[string]any)
	if !ok {
		return value, nil
	}
	if ref, ok := schema["$ref"].(string); ok {
		node, err := b.node(ref)
		if err != nil {
			return nil, err
		}
		value, err = b.project(node, ref, value, depth+1, excludeNull)
		if err != nil {
			return nil, err
		}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		if options, ok := schema[keyword].([]any); ok {
			for index, option := range options {
				location := fmt.Sprintf("%s/%s/%d", pointer, keyword, index)
				if keyword != "allOf" {
					compiled, err := b.schema(location)
					if err != nil {
						return nil, err
					}
					if compiled.Validate(value) != nil {
						continue
					}
				}
				var err error
				value, err = b.project(option, location, value, depth+1, excludeNull)
				if err != nil {
					return nil, err
				}
				if keyword != "allOf" {
					break
				}
			}
		}
	}
	switch instance := value.(type) {
	case map[string]any:
		properties, _ := schema["properties"].(map[string]any)
		for key, item := range instance {
			property, known := properties[key]
			if !known {
				if additional, ok := schema["additionalProperties"].(map[string]any); ok {
					converted, err := b.project(additional, pointer+"/additionalProperties", item, depth+1, excludeNull)
					if err != nil {
						return nil, err
					}
					instance[key] = converted
				}
				continue
			}
			if declaration, ok := property.(map[string]any); ok {
				if ((excludeNull || declaration["x-fpl-exclude-null"] == true) && item == nil) || (declaration["x-fpl-exclude-falsy"] == true && jsonFalsy(item)) {
					delete(instance, key)
					continue
				}
			}
			converted, err := b.project(property, pointer+"/properties/"+escape(key), item, depth+1, excludeNull)
			if err != nil {
				return nil, err
			}
			instance[key] = converted
		}
	case []any:
		if itemSchema, ok := schema["items"]; ok {
			for index, item := range instance {
				converted, err := b.project(itemSchema, pointer+"/items", item, depth+1, excludeNull)
				if err != nil {
					return nil, err
				}
				instance[index] = converted
			}
		}
	}
	return value, nil
}
func jsonFalsy(value any) bool {
	switch item := value.(type) {
	case nil:
		return true
	case bool:
		return !item
	case string:
		return item == ""
	case []any:
		return len(item) == 0
	case map[string]any:
		return len(item) == 0
	case json.Number:
		mantissa := strings.SplitN(strings.ToLower(string(item)), "e", 2)[0]
		for _, char := range mantissa {
			if char != '0' && char != '-' && char != '.' {
				return false
			}
		}
		return true
	}
	return false
}
