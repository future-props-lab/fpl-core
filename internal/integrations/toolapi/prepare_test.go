package toolapi

import (
	_ "embed"
	"encoding/json"
	"strings"
	"testing"
)

//go:embed source-http.json
var sourceHTTP []byte

func TestSourceHTTPRequestOutcomes(t *testing.T) {
	var rows []struct {
		Label      string
		Definition struct {
			Method           string
			URL              string
			AuthKind         string          `json:"auth_kind"`
			AuthHeaderName   string          `json:"auth_header_name"`
			ParametersSchema json.RawMessage `json:"parameters_schema"`
			QueryTemplate    json.RawMessage `json:"query_template"`
			BodyTemplate     json.RawMessage `json:"body_template"`
		}
		Input    json.RawMessage
		Expected struct {
			URL, Body, Authorization string
			APIKey                   string `json:"api_key"`
			ContentType              string `json:"content_type"`
			ProxyAuthorization       string `json:"proxy_authorization"`
		}
	}
	if err := json.Unmarshal(sourceHTTP, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		t.Run(row.Label, func(t *testing.T) {
			d := row.Definition
			out, err := Prepare(Definition{Method: d.Method, URL: d.URL, AuthKind: d.AuthKind, AuthHeaderName: d.AuthHeaderName, ParametersSchema: d.ParametersSchema, QueryTemplate: d.QueryTemplate, BodyTemplate: d.BodyTemplate}, "synthetic-source-proof", row.Input)
			if err != nil {
				t.Fatal(err)
			}
			if out.URL != row.Expected.URL || string(out.Body) != row.Expected.Body || out.Headers.Get("Authorization") != row.Expected.Authorization || out.Headers.Get("X-Synthetic-Key") != row.Expected.APIKey || out.Headers.Get("Content-Type") != row.Expected.ContentType {
				t.Fatalf("url=%q want=%q body=%q want=%q headers=%v", out.URL, row.Expected.URL, out.Body, row.Expected.Body, out.Headers)
			}
			if out.Headers.Get("Proxy-Authorization") != row.Expected.ProxyAuthorization {
				t.Fatal("explicit configured header changed")
			}
		})
	}
}

func TestPrepareBoundsExpansionAndFreezesSourceOrder(t *testing.T) {
	base := Definition{Method: "POST", URL: "https://synthetic.invalid/", AuthKind: "none", ParametersSchema: json.RawMessage(`{"type":"object"}`), QueryTemplate: json.RawMessage(`{}`)}
	input := json.RawMessage(`{"value":"` + strings.Repeat("x", 900000) + `"}`)
	base.BodyTemplate = json.RawMessage(`[` + strings.TrimSuffix(strings.Repeat(`"{{value}}",`, 10), ",") + `]`)
	if _, err := Prepare(base, "", input); err == nil {
		t.Fatal("unbounded body expansion accepted")
	}
	base.BodyTemplate = nil
	base.QueryTemplate = json.RawMessage(`{"query":["{{value}}","{{value}}"]}`)
	if _, err := Prepare(base, "", input); err == nil {
		t.Fatal("unbounded query expansion accepted")
	}
	base.QueryTemplate = json.RawMessage(`{}`)
	base.BodyTemplate = json.RawMessage(`{"last":"{{value}}","first":null}`)
	out, err := Prepare(base, "", json.RawMessage(`{"value":{"z":1,"a":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	for i := range base.BodyTemplate {
		base.BodyTemplate[i] = ' '
	}
	if string(out.Body) != `{"last":{"z":1,"a":2},"first":null}` {
		t.Fatal("source order or frozen body changed", string(out.Body))
	}
}

func TestPrepareRejectsInvalidInputAndNeverLoadsRemoteSchema(t *testing.T) {
	base := Definition{Method: "POST", URL: "https://synthetic.invalid/", AuthKind: "none", QueryTemplate: json.RawMessage(`{}`), ParametersSchema: json.RawMessage(`{"type":"object","required":["message"],"properties":{"message":{"type":"string"}},"additionalProperties":false}`)}
	for _, raw := range []string{`[]`, `null`, `{}`, `{"message":2}`, `{"message":"ok","extra":true}`, `{"message":"ok"} {}`} {
		if _, err := Prepare(base, "", json.RawMessage(raw)); err == nil {
			t.Fatal("invalid input accepted", raw)
		}
	}
	base.ParametersSchema = json.RawMessage(`{"type":"object","$ref":"https://synthetic.invalid/private-schema"}`)
	if _, err := Prepare(base, "", json.RawMessage(`{}`)); err == nil {
		t.Fatal("remote schema was accepted")
	}
}
