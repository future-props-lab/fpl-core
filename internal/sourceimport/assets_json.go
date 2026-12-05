package sourceimport

import (
	"encoding/json"
	"io"
	"strings"
)

// Walk tokens rather than building a second object graph for historical JSON.
// Large/deep/ambiguous objects remain preserved in SQLite and require review.
func assetsVisitJSON(raw string, visit func(key, value string)) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	tokens, keys := 0, 0
	var walk func(int, string) error
	walk = func(depth int, key string) error {
		tokens++
		if depth > 40 || tokens > 500000 {
			return assetsInvalid()
		}
		token, err := d.Token()
		if err != nil {
			return assetsInvalid()
		}
		if v, ok := token.(string); ok {
			if visit != nil {
				visit(key, v)
			}
			return nil
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, err := d.Token()
				name, ok := k.(string)
				keys++
				if err != nil || !ok || seen[name] || keys > 100000 {
					return assetsInvalid()
				}
				seen[name] = true
				if err = walk(depth+1, name); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return assetsInvalid()
			}
		case '[':
			for d.More() {
				if err := walk(depth+1, ""); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return assetsInvalid()
			}
		default:
			return assetsInvalid()
		}
		return nil
	}
	if err := walk(0, ""); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return assetsInvalid()
	}
	return nil
}
