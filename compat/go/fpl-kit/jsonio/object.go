// Package jsonio preserves the original fpl-kit import path.
package jsonio

import (
	"encoding/json"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func Object(known any, extra map[string]json.RawMessage) ([]byte, error) {
	return toolkit.Object(known, extra)
}
