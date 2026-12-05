// Package fault preserves the original fpl-kit import path.
package fault

import (
	"net/http"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Error = toolkit.Error

func New(status int, code, detail string) *Error {
	return toolkit.New(status, code, detail)
}

func Revision(expected, current int64, snapshot any) error {
	return toolkit.Revision(expected, current, snapshot)
}

func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	toolkit.WriteProblem(w, r, err)
}

func Write(w http.ResponseWriter, err error) {
	toolkit.Write(w, err)
}
