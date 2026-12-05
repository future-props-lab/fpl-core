package redact

import (
	"bytes"
	"encoding/json"
	"fmt"
)

func JSON(raw []byte, secrets []string) (json.RawMessage, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	filter := variants(secrets)
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var clean func(any, int) (any, error)
	clean = func(value any, depth int) (any, error) {
		if depth > 128 {
			return nil, fmt.Errorf("结果嵌套超过限制")
		}
		switch v := value.(type) {
		case string:
			return apply(v, filter), nil
		case []any:
			for i, item := range v {
				var err error
				v[i], err = clean(item, depth+1)
				if err != nil {
					return nil, err
				}
			}
		case map[string]any:
			out := make(map[string]any, len(v))
			for key, item := range v {
				result, err := clean(item, depth+1)
				if err != nil {
					return nil, err
				}
				out[apply(key, filter)] = result
			}
			return out, nil
		}
		return value, nil
	}
	value, err := clean(value, 0)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
