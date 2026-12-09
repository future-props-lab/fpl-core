package contract

import (
	"encoding/json"
	"fmt"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"strings"
)

// Constraint descriptions use schema expectations, never the rejected value.
func constraintReason(e jsonschema.ErrorKind) string {
	switch k := e.(type) {
	case *kind.Type:
		names := map[string]string{"integer": "整数", "number": "数字", "string": "文本", "boolean": "布尔值", "array": "列表", "object": "对象", "null": "空值"}
		want := []string{}
		for _, t := range k.Want {
			want = append(want, names[t])
		}
		return "应为" + strings.Join(want, "或")
	case *kind.Required:
		return "缺少必填字段：" + strings.Join(k.Missing, "、")
	case *kind.Minimum:
		v, _ := k.Want.Float64()
		return fmt.Sprintf("不能小于%g", v)
	case *kind.Maximum:
		v, _ := k.Want.Float64()
		return fmt.Sprintf("不能大于%g", v)
	case *kind.ExclusiveMinimum:
		v, _ := k.Want.Float64()
		return fmt.Sprintf("必须大于%g", v)
	case *kind.ExclusiveMaximum:
		v, _ := k.Want.Float64()
		return fmt.Sprintf("必须小于%g", v)
	case *kind.MultipleOf:
		v, _ := k.Want.Float64()
		return fmt.Sprintf("必须是%g的整数倍", v)
	case *kind.MinLength:
		return fmt.Sprintf("至少需要%d个字符", k.Want)
	case *kind.MaxLength:
		return fmt.Sprintf("最多允许%d个字符", k.Want)
	case *kind.MinItems:
		return fmt.Sprintf("至少需要%d项", k.Want)
	case *kind.MaxItems:
		return fmt.Sprintf("最多允许%d项", k.Want)
	case *kind.Enum:
		choices := []string{}
		for _, v := range k.Want {
			switch v.(type) {
			case string, float64, bool, json.Number:
				choices = append(choices, fmt.Sprint(v))
			}
			if len(choices) >= 8 {
				break
			}
		}
		if len(choices) > 0 {
			return "可选值为：" + strings.Join(choices, "、")
		}
		return "不在允许的选项内"
	case *kind.Const:
		return "与当前类型要求的固定值不一致"
	case *kind.AdditionalProperties:
		return "包含未声明的字段，请检查字段名"
	case *kind.Format:
		return "格式不符合" + k.Want + "要求"
	case *kind.Pattern:
		return "文本格式不正确"
	case *kind.UniqueItems:
		return "列表中不能有重复项"
	default:
		return "不符合此字段的接口要求"
	}
}
