package jsonio

import (
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeExplainsMalformedTypedUnknownAndOversizedRequests(t *testing.T) {
	for _, tc := range []struct {
		body, want string
		limit      int64
		status     int
	}{{`{"count":`, "不完整", 100, 422}, {`{"count":"private-value"}`, "count", 100, 422}, {`{"unknown":3}`, "未声明", 100, 422}, {`{"count":12345}`, "超过接口上限", 5, 413}, {`{"count":2,}`, "JSON格式错误", 100, 422}} {
		_, err := Decode[struct {
			Count int `json:"count"`
		}](httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(tc.body)), tc.limit)
		var p *fault.Error
		if !errors.As(err, &p) || p.Status != tc.status || !strings.Contains(p.Detail, tc.want) || strings.Contains(p.Detail, "private-value") {
			t.Fatal(err)
		}
	}
}
