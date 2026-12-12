package operations

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

// ProjectRequestID returns an empty string only when the optional creation
// header is absent. Each provider owns its default identity and response.
// One field is one opaque ID, including any comma in its value.
func ProjectRequestID(header http.Header) (string, error) {
	values := header.Values("X-FPL-Operation-ID")
	if len(values) == 0 {
		return "", nil
	}
	if len(values) != 1 || !utf8.ValidString(values[0]) || strings.TrimSpace(values[0]) == "" {
		return "", fault.New(422, "validation_error", "项目创建需要单个非空操作编号")
	}
	if err := validateFields(fieldLimit{values[0], 64}); err != nil {
		return "", err
	}
	return values[0], nil
}

// ProjectRequestIDOrNew is for providers that allocate an ID only when the
// header is absent. An invalid or duplicated header is never replaced.
func ProjectRequestIDOrNew(header http.Header) (string, error) {
	id, err := ProjectRequestID(header)
	if id == "" && err == nil {
		id = uuid.NewString()
	}
	return id, err
}
