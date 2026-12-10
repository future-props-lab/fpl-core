// Package filebrowserhttp holds the shared HTTP policy of the native and embedded library adapters.
package filebrowserhttp

import (
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"mime"
	"net/http"
	"strings"
)

func PrepareContent(w http.ResponseWriter, entry protocol.LibraryEntry, download bool) {
	safe := (strings.HasPrefix(entry.MIMEType, "image/") || strings.HasPrefix(entry.MIMEType, "audio/") || strings.HasPrefix(entry.MIMEType, "video/")) && entry.MIMEType != "image/svg+xml"
	media, disposition := "application/octet-stream", "attachment"
	if safe {
		media = entry.MIMEType
		disposition = "inline"
	}
	if download {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": entry.Name}))
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+entry.SHA256+`"`)
}

// PrepareArchive is identical for native Core and audience-bound application gateways.
func PrepareArchive(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="files.zip"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
