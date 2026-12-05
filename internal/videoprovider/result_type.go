package videoprovider

// GeneratedMediaType exposes the same pinned Source MIME/magic classification
// used by DownloadResult for a later local-only original verification.
func GeneratedMediaType(head []byte, contentType string) (kind, mime, extension string) {
	return generatedType(head, contentType)
}
