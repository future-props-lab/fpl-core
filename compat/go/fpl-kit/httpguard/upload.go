// Package httpguard preserves the original fpl-kit import path.
package httpguard

import (
	"mime/multipart"
	"net/http"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

func UploadPart(r *http.Request, field string) (*multipart.Part, string, error) {
	return toolkit.UploadPart(r, field)
}
