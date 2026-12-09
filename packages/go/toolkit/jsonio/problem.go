package jsonio

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"io"
	"net/http"
	"reflect"
	"strings"
)

func decodeProblem(err error) error {
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return fault.New(413, "request_too_large", fmt.Sprintf("请求内容超过接口上限（%d字节），请减少内容或文件大小", size.Limit))
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fault.New(422, "invalid_request", fmt.Sprintf("JSON格式错误：请检查第%d字节附近的括号、引号和逗号", syntax.Offset))
	}
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) {
		field := typed.Field
		if field == "" {
			field = "请求体"
		}
		want := map[reflect.Kind]string{reflect.Int: "整数", reflect.Int64: "整数", reflect.Uint: "非负整数", reflect.Uint64: "非负整数", reflect.Float32: "数字", reflect.Float64: "数字", reflect.String: "文本", reflect.Bool: "布尔值", reflect.Slice: "列表", reflect.Array: "列表", reflect.Map: "对象", reflect.Struct: "对象"}[typed.Type.Kind()]
		if want == "" {
			want = "接口声明的数据类型"
		}
		return fault.New(422, "invalid_request", field+"的数据类型不正确，应为"+want)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fault.New(422, "invalid_request", "请求体为空或JSON内容不完整，请补全后再提交")
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		field := []rune(strings.TrimPrefix(err.Error(), "json: unknown field "))
		if len(field) > 160 {
			field = field[:160]
		}
		return fault.New(422, "invalid_request", "请求包含接口未声明的字段："+string(field))
	}
	return fault.New(422, "invalid_request", "请求内容无法读取，请检查JSON编码和请求格式")
}
