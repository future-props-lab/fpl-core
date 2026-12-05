// Package toolapi prepares and invokes one frozen Tool API request. It owns no
// account, SQL transaction, task queue or retry policy.
package toolapi

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// Python's Unicode \s also includes the four ASCII information separators.
const pythonWhitespace = `[\x{0009}-\x{000d}\x{001c}-\x{0020}\x{0085}\x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]*`

var placeholder = regexp.MustCompile(`\{\{` + pythonWhitespace + `([A-Za-z_][A-Za-z0-9_]*)` + pythonWhitespace + `\}\}`)

// Render preserves the source's typed whole-field substitution. Objects and
// arrays may occupy a whole value, but cannot be interpolated into strings.
func Render(value any, input map[string]any) (any, error) {
	return render(value, input, 0)
}

func render(value any, input map[string]any, depth int) (any, error) {
	if depth > 128 {
		return nil, fmt.Errorf("模板嵌套超过限制")
	}
	switch v := value.(type) {
	case object:
		out := make(object, len(v))
		for i, item := range v {
			value, err := render(item.value, input, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = member{item.key, value}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			var err error
			out[k], err = render(item, input, depth+1)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			var err error
			out[i], err = render(item, input, depth+1)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	case string:
		matches := placeholder.FindAllStringSubmatchIndex(v, -1)
		var out strings.Builder
		previous := 0
		for _, match := range matches {
			key := v[match[2]:match[3]]
			item, ok := input[key]
			if !ok {
				return nil, fmt.Errorf("缺少输入字段：%s", key)
			}
			if match[0] == 0 && match[1] == len(v) {
				return item, nil
			}
			if _, ok := item.(map[string]any); ok {
				return nil, fmt.Errorf("字段 %s 不能嵌入字符串", key)
			}
			if _, ok := item.(object); ok {
				return nil, fmt.Errorf("字段 %s 不能嵌入字符串", key)
			}
			if _, ok := item.([]any); ok {
				return nil, fmt.Errorf("字段 %s 不能嵌入字符串", key)
			}
			text, err := scalar(item)
			if err != nil {
				return nil, err
			}
			out.WriteString(v[previous:match[0]])
			out.WriteString(text)
			previous = match[1]
		}
		out.WriteString(v[previous:])
		result := out.String()
		if strings.Contains(result, "{{") || strings.Contains(result, "}}") {
			return nil, fmt.Errorf("模板仅支持 {{field}} 占位符")
		}
		return result, nil
	default:
		return value, nil
	}
}

func scalar(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case nil:
		return "None", nil
	case bool:
		if v {
			return "True", nil
		}
		return "False", nil
	case json.Number, float64, float32, int, int64, int32, uint, uint64:
		raw, err := jsonio.PythonJSONCompact(value)
		return string(raw), err
	default:
		return "", fmt.Errorf("模板输入必须是 JSON 值")
	}
}
