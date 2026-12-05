package toolapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/future-props-lab/fpl-core/internal/integrations/httpendpoint"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Definition is an execution snapshot supplied by an account-bound repository.
// Raw templates retain the source's object order without coupling to SQL rows.
// Secret is passed separately and never becomes part of the public definition.
type Definition struct {
	Method           string
	URL              string
	AuthKind         string
	AuthHeaderName   string
	ParametersSchema json.RawMessage
	QueryTemplate    json.RawMessage
	BodyTemplate     json.RawMessage
	SensitiveResult  bool
}

type closedSchemaLoader struct{}

func (closedSchemaLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("输入校验不加载外部 Schema")
}

func invalidInput() error {
	return fault.New(422, "invalid_integration_input", "输入或模板不符合工具 API 定义")
}

// Prepare validates input and renders the complete request before admission or
// network I/O. Its output owns its bytes; later config/input edits cannot alter it.
func Prepare(def Definition, secret string, raw json.RawMessage) (HTTPRequest, error) {
	var out HTTPRequest
	if len(raw) > 1<<20 || len(def.ParametersSchema) > 1<<20 || len(def.QueryTemplate) > 1<<20 || len(def.BodyTemplate) > 1<<20 {
		return out, invalidInput()
	}
	input, err := decodeValue(raw)
	if err != nil {
		return out, invalidInput()
	}
	fields, ok := input.(object)
	if !ok {
		return out, invalidInput()
	}
	var schema any
	if _, err := decodeValue(def.ParametersSchema); err != nil {
		return out, invalidInput()
	}
	decoder := json.NewDecoder(bytes.NewReader(def.ParametersSchema))
	decoder.UseNumber()
	if decoder.Decode(&schema) != nil {
		return out, invalidInput()
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(closedSchemaLoader{})
	const schemaURL = "urn:fpl:integration:input"
	if compiler.AddResource(schemaURL, schema) != nil {
		return out, invalidInput()
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil {
		return out, invalidInput()
	}
	var plain any
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&plain) != nil || compiled.Validate(plain) != nil {
		return out, invalidInput()
	}
	values := map[string]any{}
	for _, field := range fields {
		values[field.key] = field.value
	}
	queryRaw := def.QueryTemplate
	if len(queryRaw) == 0 {
		queryRaw = json.RawMessage(`{}`)
	}
	query, err := decodeValue(queryRaw)
	if err != nil {
		return out, invalidInput()
	}
	query, err = Render(query, values)
	if err != nil {
		return out, invalidInput()
	}
	queryObject, ok := query.(object)
	if !ok {
		return out, invalidInput()
	}
	queryText, err := queryString(queryObject)
	if err != nil {
		return out, invalidInput()
	}
	endpoint, err := httpendpoint.Normalize(def.URL)
	if err != nil {
		return out, invalidInput()
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return out, invalidInput()
	}
	// httpx params replaces the URL's original query, including an empty map.
	u.RawQuery, u.ForceQuery = queryText, false
	out.URL, out.Method = u.String(), def.Method
	out.Headers = make(http.Header)
	if len(def.BodyTemplate) != 0 {
		body, err := decodeValue(def.BodyTemplate)
		if err != nil {
			return HTTPRequest{}, invalidInput()
		}
		body, err = Render(body, values)
		if err != nil {
			return HTTPRequest{}, invalidInput()
		}
		if body != nil {
			out.Body, err = sourceJSON(body)
			if err != nil {
				return HTTPRequest{}, invalidInput()
			}
			out.Headers.Set("Content-Type", "application/json")
		}
	}
	switch def.AuthKind {
	case "none":
		secret = ""
	case "bearer":
		if secret != "" {
			out.Headers.Set("Authorization", "Bearer "+secret)
		}
	case "api_key":
		if secret != "" {
			out.Headers.Set(def.AuthHeaderName, secret)
		}
	default:
		return HTTPRequest{}, invalidInput()
	}
	out.Secrets, out.SensitiveResult = []string{secret}, def.SensitiveResult
	return out, nil
}
