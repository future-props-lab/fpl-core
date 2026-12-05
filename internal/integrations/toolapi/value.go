package toolapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type member struct {
	key   string
	value any
}
type object []member

// Keep insertion order: a query value may be a Python dict repr, where ordering
// is part of the transmitted string. A map round trip would change that value.
func decodeValue(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 128 {
			return nil, fmt.Errorf("输入嵌套超过限制")
		}
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if token == json.Delim('{') {
			out := object{}
			indices := map[string]int{}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				value, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				name := key.(string)
				if index, ok := indices[name]; ok {
					out[index].value = value
				} else {
					indices[name] = len(out)
					out = append(out, member{name, value})
				}
			}
			_, err := decoder.Token()
			return out, err
		}
		if token == json.Delim('[') {
			out := []any{}
			for decoder.More() {
				value, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				out = append(out, value)
			}
			_, err := decoder.Token()
			return out, err
		}
		if _, ok := token.(json.Delim); ok {
			return nil, fmt.Errorf("输入 JSON 无效")
		}
		return token, nil
	}
	out, err := read(0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("输入 JSON 无效")
	}
	return out, nil
}

func sourceJSON(value any) ([]byte, error) {
	var out strings.Builder
	var write func(any) error
	write = func(value any) error {
		if out.Len() > 8<<20 {
			return fmt.Errorf("展开后的请求超过限制")
		}
		switch v := value.(type) {
		case object:
			out.WriteByte('{')
			for i, item := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				key, err := jsonio.PythonJSONCompact(item.key)
				if err != nil {
					return err
				}
				out.Write(key)
				out.WriteByte(':')
				if err := write(item.value); err != nil {
					return err
				}
			}
			out.WriteByte('}')
		case []any:
			out.WriteByte('[')
			for i, item := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				if err := write(item); err != nil {
					return err
				}
			}
			out.WriteByte(']')
		default:
			raw, err := jsonio.PythonJSONCompact(value)
			if err != nil {
				return err
			}
			out.Write(raw)
		}
		if out.Len() > 8<<20 {
			return fmt.Errorf("展开后的请求超过限制")
		}
		return nil
	}
	err := write(value)
	if err != nil {
		return nil, err
	}
	return []byte(out.String()), err
}
