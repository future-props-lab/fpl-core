package jsonio

import "encoding/json"

// Object overlays known fields while retaining opaque persisted extension fields.
// Callers pass a method-free alias to avoid invoking their own MarshalJSON recursively.
func Object(known any, extra map[string]json.RawMessage) ([]byte, error) {
	raw, err := json.Marshal(known)
	if err != nil {
		return nil, err
	}
	result := map[string]json.RawMessage{}
	for key, value := range extra {
		result[key] = value
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for key, value := range fields {
		result[key] = value
	}
	return json.Marshal(result)
}
