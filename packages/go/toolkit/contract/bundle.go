// Package contract validates application-owned JSON contracts without network or sibling code access.
// It handles structural validation and explicit static defaults; domain invariants remain with the provider.
package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const resourceURL = "https://fpl.invalid/embedded-contract.json"

type noLoader struct{}

func (noLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("external contract references are forbidden")
}

type Bundle struct {
	document           map[string]any
	compiler           *jsonschema.Compiler
	mu                 sync.Mutex
	compiled           map[string]*jsonschema.Schema
	pythonNumericTypes bool
}

func New(raw []byte) (*Bundle, error) {
	value, err := decode(raw)
	if err != nil {
		return nil, err
	}
	doc, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("contract must be an object")
	}
	definitions, ok := doc["$defs"].(map[string]any)
	if !ok || len(definitions) == 0 {
		return nil, fmt.Errorf("contract requires named local definitions")
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(noLoader{})
	if err := compiler.AddResource(resourceURL, doc); err != nil {
		return nil, err
	}
	bundle := &Bundle{document: doc, compiler: compiler, compiled: map[string]*jsonschema.Schema{}, pythonNumericTypes: doc["x-fpl-python-numeric-types"] == true}
	names := make([]string, 0, len(definitions))
	for name := range definitions {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if _, err := bundle.schema("#/$defs/" + escape(name)); err != nil {
			return nil, fmt.Errorf("invalid embedded contract %s: %w", name, err)
		}
	}
	return bundle, nil
}
func escape(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}
func decode(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("expected single JSON value")
	}
	return value, nil
}
func clone(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return decode(raw)
}
func (b *Bundle) schema(pointer string) (*jsonschema.Schema, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if schema := b.compiled[pointer]; schema != nil {
		return schema, nil
	}
	schema, err := b.compiler.Compile(resourceURL + pointer)
	if err != nil {
		return nil, err
	}
	b.compiled[pointer] = schema
	return schema, nil
}
func (b *Bundle) node(pointer string) (any, error) {
	if !strings.HasPrefix(pointer, "#/") {
		return nil, fmt.Errorf("only embedded JSON pointers are allowed")
	}
	path, err := url.PathUnescape(pointer[2:])
	if err != nil {
		return nil, err
	}
	var node any = b.document
	for _, key := range strings.Split(path, "/") {
		key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
		switch value := node.(type) {
		case map[string]any:
			var ok bool
			node, ok = value[key]
			if !ok {
				return nil, fmt.Errorf("unknown embedded schema")
			}
		case []any:
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || index >= len(value) {
				return nil, fmt.Errorf("invalid embedded schema index")
			}
			node = value[index]
		default:
			return nil, fmt.Errorf("invalid embedded schema pointer")
		}
	}
	return node, nil
}
func invalid() error { return fault.New(422, "validation_error", "文档字段不符合接口约定") }

// Expose only declaration names and JSON locations, never invalid values
// (which may contain credentials, prompts or private document content).
func invalidFields(name string, err error) error {
	var validation *jsonschema.ValidationError
	if !errors.As(err, &validation) {
		return invalid()
	}
	paths := []string{}
	var visit func(*jsonschema.ValidationError)
	visit = func(e *jsonschema.ValidationError) {
		if len(paths) >= 3 {
			return
		}
		if len(e.Causes) > 0 {
			for _, child := range e.Causes {
				visit(child)
			}
			return
		}
		// A null fallback in an optional union is not an instruction to erase
		// an invalid supplied object. Report the actual field constraint.
		if t, ok := e.ErrorKind.(*kind.Type); ok && len(t.Want) == 1 && t.Want[0] == "null" {
			return
		}
		parts := make([]string, len(e.InstanceLocation))
		for i, p := range e.InstanceLocation {
			parts[i] = escape(p)
		}
		path := "/" + strings.Join(parts, "/")
		if len(path) > 160 {
			path = path[:160] + "…"
		}
		reason := path + "：" + constraintReason(e.ErrorKind)
		if !slices.Contains(paths, reason) {
			paths = append(paths, reason)
		}
	}
	visit(validation)
	slices.Sort(paths)
	return fault.New(422, "validation_error", "文档字段不符合接口约定（"+name+"："+strings.Join(paths, "；")+"）")
}

// Normalize returns a detached canonical JSON object with declared defaults, then validates it.
// It never replaces missing business storage, generates identifiers or runs custom domain code.
func (b *Bundle) Normalize(name string, raw []byte) (json.RawMessage, error) {
	return b.normalize(name, raw, false)
}

// NormalizePython preserves declared float fields in the legacy JSON serializer,
// including static defaults, when producing operation receipt fingerprints.
// It does not coerce arbitrary strings or replace provider semantic validation.
func (b *Bundle) NormalizePython(name string, raw []byte) (json.RawMessage, error) {
	return b.normalize(name, raw, true)
}
func (b *Bundle) normalize(name string, raw []byte, pythonNumbers bool) (json.RawMessage, error) {
	value, err := decode(raw)
	if err != nil {
		return nil, invalid()
	}
	pointer := "#/$defs/" + escape(name)
	node, err := b.node(pointer)
	if err != nil {
		return nil, err
	}
	original := value
	value, err = b.defaults(node, pointer, value, 0, pythonNumbers)
	if err != nil {
		if schema, compileErr := b.schema(pointer); compileErr == nil {
			if validation := schema.Validate(original); validation != nil {
				return nil, invalidFields(name, validation)
			}
		}
		return nil, err
	}
	schema, err := b.schema(pointer)
	if err != nil {
		return nil, err
	}
	if err := schema.Validate(value); err != nil {
		return nil, invalidFields(name, err)
	}
	result, err := json.Marshal(value)
	return result, err
}
func (b *Bundle) Validate(name string, raw []byte) error {
	value, err := decode(raw)
	if err != nil {
		return invalid()
	}
	schema, err := b.schema("#/$defs/" + escape(name))
	if err != nil {
		return err
	}
	if err := schema.Validate(value); err != nil {
		return invalidFields(name, err)
	}
	return nil
}
func (b *Bundle) defaults(rawSchema any, pointer string, value any, depth int, pythonNumbers bool) (any, error) {
	if depth > 128 {
		return nil, invalid()
	}
	schema, ok := rawSchema.(map[string]any)
	if !ok {
		return value, nil
	}
	if ref, ok := schema["$ref"].(string); ok {
		node, err := b.node(ref)
		if err != nil {
			return nil, err
		}
		value, err = b.defaults(node, ref, value, depth+1, pythonNumbers)
		if err != nil {
			return nil, err
		}
	}
	for _, keyword := range []string{"allOf"} {
		if options, ok := schema[keyword].([]any); ok {
			for index, option := range options {
				var err error
				value, err = b.defaults(option, fmt.Sprintf("%s/%s/%d", pointer, keyword, index), value, depth+1, pythonNumbers)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	for _, keyword := range []string{"anyOf", "oneOf"} {
		if options, ok := schema[keyword].([]any); ok {
			matched := false
			indices := make([]int, len(options))
			for index := range options {
				indices[index] = index
			}
			if pythonNumbers && b.pythonNumericTypes && keyword == "anyOf" {
				if number, ok := value.(json.Number); ok && strings.ContainsAny(string(number), ".eE") {
					integerIndex, numberIndex := -1, -1
					for index, option := range options {
						if node, ok := option.(map[string]any); ok && len(node) == 1 {
							if node["type"] == "integer" {
								integerIndex = index
							}
							if node["type"] == "number" {
								numberIndex = index
							}
						}
					}
					if integerIndex >= 0 && numberIndex >= 0 {
						indices = append([]int{numberIndex}, append(indices[:numberIndex], indices[numberIndex+1:]...)...)
					}
				}
			}
			for _, index := range indices {
				option := options[index]
				candidate, err := clone(value)
				if err != nil {
					return nil, err
				}
				location := fmt.Sprintf("%s/%s/%d", pointer, keyword, index)
				candidate, err = b.defaults(option, location, candidate, depth+1, pythonNumbers)
				if err != nil {
					continue
				}
				branch, err := b.schema(location)
				if err != nil {
					return nil, err
				}
				if branch.Validate(candidate) == nil {
					value = candidate
					matched = true
					break
				}
			}
			if !matched {
				return nil, invalid()
			}
		}
	}
	switch instance := value.(type) {
	case map[string]any:
		if aliases, ok := schema["x-fpl-field-names"].(map[string]any); ok {
			for name, target := range aliases {
				alias, ok := target.(string)
				if !ok || name == alias {
					return nil, invalid()
				}
				item, present := instance[name]
				if !present {
					continue
				}
				if _, duplicate := instance[alias]; duplicate {
					if schema["x-fpl-extra"] != "ignore" {
						return nil, invalid()
					}
				} else {
					instance[alias] = item
				}
				delete(instance, name)
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		keys := make([]string, 0, len(properties))
		for key := range properties {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			property := properties[key]
			item, exists := instance[key]
			if !exists {
				if declaration, ok := property.(map[string]any); ok {
					if fallback, ok := declaration["default"]; ok {
						var err error
						item, err = clone(fallback)
						if err != nil {
							return nil, err
						}
						exists = true
					}
				}
			}
			if exists {
				normalized, err := b.defaults(property, pointer+"/properties/"+escape(key), item, depth+1, pythonNumbers)
				if err != nil {
					return nil, err
				}
				instance[key] = normalized
			}
		}
		for key, item := range instance {
			if _, known := properties[key]; known {
				continue
			}
			if schema["x-fpl-extra"] == "ignore" {
				delete(instance, key)
				continue
			}
			if additional, ok := schema["additionalProperties"].(map[string]any); ok {
				normalized, err := b.defaults(additional, pointer+"/additionalProperties", item, depth+1, pythonNumbers)
				if err != nil {
					return nil, err
				}
				instance[key] = normalized
			}
		}
	case []any:
		if itemSchema, ok := schema["items"]; ok {
			for index, item := range instance {
				normalized, err := b.defaults(itemSchema, pointer+"/items", item, depth+1, pythonNumbers)
				if err != nil {
					return nil, err
				}
				instance[index] = normalized
			}
		}
	}
	if pythonNumbers && schema["type"] == "number" {
		if original, ok := value.(json.Number); ok {
			n, err := original.Float64()
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, invalid()
			}
			encoded := strconv.FormatFloat(n, 'g', -1, 64)
			if !strings.ContainsAny(encoded, ".eE") {
				encoded += ".0"
			}
			value = json.Number(encoded)
		}
	}
	if pythonNumbers && b.pythonNumericTypes && schema["type"] == "integer" {
		if original, ok := value.(json.Number); ok {
			var exact jsonio.Integer64
			if exact.UnmarshalJSON([]byte(original)) == nil {
				value = json.Number(strconv.FormatInt(int64(exact), 10))
			}
		}
	}
	return value, nil
}
