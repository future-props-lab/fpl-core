// Package httpguard preserves the original fpl-kit import path.
package httpguard

import (
	"net/http"
	"net/url"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

func Origin(raw string) (*url.URL, error) {
	return toolkit.Origin(raw)
}

func Boundary(origin string, next http.Handler) (http.Handler, error) {
	return toolkit.Boundary(origin, next)
}
