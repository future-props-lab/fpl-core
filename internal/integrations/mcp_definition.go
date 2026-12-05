package integrations

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"strings"
	"unicode/utf8"
)

func prepareMCP(change Change, raw json.RawMessage, cipher CredentialCipher) (Change, error) {
	var input struct {
		McpDefinition
		Bearer           string            `json:"bearer_token"`
		Headers          map[string]string `json:"headers"`
		Environment      map[string]string `json:"environment"`
		ClearBearer      bool              `json:"clear_bearer_token"`
		ClearHeaders     bool              `json:"clear_headers"`
		ClearEnvironment bool              `json:"clear_environment"`
		Expected         int64             `json:"expected_revision"`
	}
	model := "McpCreateIn"
	if change.Action == "update" {
		model = "McpUpdateIn"
	}
	if err := normalizeBody(model, raw, &input); err != nil {
		return change, err
	}
	d := input.McpDefinition
	d.Name = textutil.Trim(d.Name)
	d.Description = textutil.Trim(d.Description)
	d.URL = textutil.Trim(d.URL)
	d.Command = textutil.Trim(d.Command)
	if d.Name == "" {
		return change, invalid()
	}
	var err error
	if d.Transport == "streamable_http" {
		d.URL, err = normalizeURL(d.URL)
		if err != nil {
			return change, err
		}
		d.Command = ""
		d.Arguments = []string{}
		input.Environment = map[string]string{}
		input.ClearEnvironment = true
	} else {
		if d.Command == "" {
			return change, invalid()
		}
		d.URL = ""
		input.Bearer = ""
		input.ClearBearer = true
	}
	if strings.ContainsAny(d.Command+d.CWD, "\x00") || strings.ContainsAny(input.Bearer, "\r\n") {
		return change, invalid()
	}
	for key, value := range input.Headers {
		if !validHeader(key) || utf8.RuneCountInString(value) > 8192 || strings.ContainsAny(value, "\r\n") {
			return change, invalid()
		}
	}
	for _, arg := range d.Arguments {
		if utf8.RuneCountInString(arg) > 4096 || strings.Contains(arg, "\x00") {
			return change, invalid()
		}
	}
	for key, value := range input.Environment {
		if utf8.RuneCountInString(key) > 120 || !environmentName.MatchString(key) || utf8.RuneCountInString(value) > 8192 || strings.Contains(value, "\x00") {
			return change, invalid()
		}
	}
	d.Tags = cleanTags(d.Tags)
	create := change.Action == "create"
	d.BearerCiphertext, err = encrypted(cipher, input.Bearer, input.ClearBearer, create)
	if err != nil {
		return change, err
	}
	d.HeadersCiphertext, d.HeaderKeys, err = encryptedMap(cipher, input.Headers, input.ClearHeaders, create)
	if err != nil {
		return change, err
	}
	d.EnvironmentCiphertext, d.EnvironmentKeys, err = encryptedMap(cipher, input.Environment, input.ClearEnvironment, create)
	if err != nil {
		return change, err
	}
	change.MCP = &d
	change.Expected = input.Expected
	return change, nil
}
