// Package sourcevalue preserves the original fpl-kit import path.
package sourcevalue

import (
	"encoding/json"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
)

func Integer(value any) (json.Number, bool) {
	return toolkit.Integer(value)
}

func Float(value any) (json.Number, bool) {
	return toolkit.Float(value)
}

func Bool(value any) (bool, bool) {
	return toolkit.Bool(value)
}
