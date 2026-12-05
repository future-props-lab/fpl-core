// Package jsonio preserves the original fpl-kit import path.
package jsonio

import (
	"net/http"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const DefaultLimit = toolkit.DefaultLimit

func Decode[T any](w http.ResponseWriter, r *http.Request, limit int64) (T, error) {
	return toolkit.Decode[T](w, r, limit)
}

func Write(w http.ResponseWriter, status int, value any) {
	toolkit.Write(w, status, value)
}

func Bytes(value any) ([]byte, error) {
	return toolkit.Bytes(value)
}
