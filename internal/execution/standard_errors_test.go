package execution

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	openai "github.com/openai/openai-go/v4"
	"strings"
	"testing"
)

func TestSDKErrorKeepsActionablePublicReasonsAndOriginalUncertainty(t *testing.T) {
	for _, tc := range []struct {
		status    int
		want      string
		uncertain bool
	}{{401, "鉴权失败", false}, {403, "拒绝访问", false}, {422, "校验", false}, {429, "限流", true}, {503, "暂不可用", true}} {
		err := sdkError(&openai.Error{StatusCode: tc.status, Message: "seconds must be 4 to 15; api_key=sk-SECRET https://private.invalid?token=secret"})
		var out *OutcomeError
		if !errors.As(err, &out) || out.Uncertain != tc.uncertain || !strings.Contains(out.Message, tc.want) || !strings.Contains(out.Message, "4 to 15") || strings.Contains(out.Message, "SECRET") || strings.Contains(out.Message, "private.invalid") {
			t.Fatal(err, out)
		}
	}
	var out *OutcomeError
	if !errors.As(sdkError(context.DeadlineExceeded), &out) || !out.Uncertain || !strings.Contains(out.Message, "超时") {
		t.Fatal(out)
	}
}
func TestValidationKeepsPublicFieldReasonWithoutCreatingAnUnknownSubmission(t *testing.T) {
	err := standardValidationError(fault.New(422, "invalid_model_parameter", "参数 width 必须按32递增"))
	var out *OutcomeError
	if !errors.As(err, &out) || out.Uncertain || !strings.Contains(out.Message, "width") {
		t.Fatal(err)
	}
	public := (&protocol.TaskError{Code: out.Code, Message: out.Message}).PublicMessage()
	if !strings.Contains(public, "32") {
		t.Fatal(public)
	}
}
