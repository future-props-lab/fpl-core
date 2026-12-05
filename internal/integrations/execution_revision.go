package integrations

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

var callIntegerText = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)
var callZeroFractionText = regexp.MustCompile(`^[+-]?[0-9]+\.0+$`)

// The original call DTO is a non-strict Pydantic integer. Keep its scalar
// coercion here, at that owned protocol boundary; the shared contract validator
// deliberately does not coerce arbitrary strings or booleans for other APIs.
func normalizeCallRevision(raw json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, invalid()
	}
	value, exists := fields["expected_revision"]
	if !exists {
		return raw, nil // the source-generated required rule reports the error
	}
	value = bytes.TrimSpace(value)
	bad := func() (json.RawMessage, error) {
		return nil, fault.New(422, "validation_error", "集成修订必须是有效整数")
	}
	switch string(value) {
	case "true":
		value = []byte("1")
	case "false":
		value = []byte("0")
	}
	if len(value) > 0 && value[0] == '"' {
		var text string
		if json.Unmarshal(value, &text) != nil {
			return bad()
		}
		text = strings.TrimSpace(text)
		if len(text) > 4300 || !callIntegerText.MatchString(text) && !callZeroFractionText.MatchString(text) {
			return bad()
		}
		text = strings.SplitN(strings.ReplaceAll(text, "_", ""), ".", 2)[0]
		negative := strings.HasPrefix(text, "-")
		text = strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(text, "+"), "-"), "0")
		if text == "" {
			text = "0"
		} else if negative {
			text = "-" + text
		}
		value = []byte(text)
	}
	var exact jsonio.Integer64
	if exact.UnmarshalJSON(value) != nil {
		return bad()
	}
	fields["expected_revision"] = json.RawMessage(strconv.FormatInt(int64(exact), 10))
	return json.Marshal(fields)
}
