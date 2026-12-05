package integrations

import (
	"encoding/json"
	"testing"
)

func TestIntegrationCallUsesOriginalRequestRulesAndOrderedFreeInput(t *testing.T) {
	input := json.RawMessage(`{"request_id":"not-a-uuid","expected_revision":"2","input":{"z":9007199254740993,"a":1.0}}`)
	parsed, err := ParseCall("tool_api", input)
	if err != nil || parsed.RequestID != "not-a-uuid" || parsed.ExpectedRevision != 2 || string(parsed.Input) != `{"z":9007199254740993,"a":1.0}` {
		t.Fatal(parsed, err)
	}
	parsed, err = ParseCall("mcp", json.RawMessage(`{"request_id":"call","expected_revision":0,"tool_name":"echo"}`))
	if err != nil || string(parsed.Input) != `{}` || parsed.ToolName != "echo" {
		t.Fatal(parsed, err)
	}
	for _, body := range []string{
		`{"request_id":"","expected_revision":0}`,
		`{"request_id":"call","expected_revision":-1}`,
		`{"request_id":"call","expected_revision":0,"application_id":"other"}`,
		`{"request_id":"call","expected_revision":0,"tool_name":"not-a-tool-api-field"}`,
		`{"request_id":"call","expected_revision":0,"input":null}`,
	} {
		if _, err := ParseCall("tool_api", json.RawMessage(body)); err == nil {
			t.Fatal("invalid source call accepted", body)
		}
	}
	if _, err = ParseCall("mcp", json.RawMessage(`{"request_id":"call","expected_revision":0}`)); err == nil {
		t.Fatal("MCP call omitted required tool")
	}
	// These coercions/rejections were compared with the extracted original
	// IntegrationCallIn.model_validate_json, rather than inferred from JSON Schema.
	for _, test := range []struct {
		value    string
		expected int64
	}{{`true`, 1}, {`false`, 0}, {`1.0`, 1}, {`"  +2.0  "`, 2}, {`"2_0"`, 20}, {`"02"`, 2}} {
		out, err := ParseCall("tool_api", json.RawMessage(`{"request_id":"scalar","expected_revision":`+test.value+`}`))
		if err != nil || out.ExpectedRevision != test.expected {
			t.Fatal(test.value, out, err)
		}
	}
	for _, value := range []string{`1.5`, `"1e0"`, `"1.0_0"`, `null`} {
		if _, err := ParseCall("tool_api", json.RawMessage(`{"request_id":"scalar","expected_revision":`+value+`}`)); err == nil {
			t.Fatal("invalid source integer accepted", value)
		}
	}
	validation, err := ParseValidationInput("tool_api", json.RawMessage(`{"ignored":true,"input":{"z":9007199254740993,"a":1.0}}`))
	if err != nil || string(validation) != `{"z":9007199254740993,"a":1.0}` {
		t.Fatal("source validation extra/default/order rules changed", string(validation), err)
	}
}
