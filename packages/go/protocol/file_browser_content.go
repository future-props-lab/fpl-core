package protocol

// LibraryContent keeps the mutable display name separate from the immutable
// resource receipt used to verify downloaded bytes.
type LibraryContent struct {
	Entry    LibraryEntry `json:"entry"`
	Original Resource     `json:"original"`
}

// MatchesOriginal compares immutable identity fields; Name belongs to the mutable display projection.
func (c LibraryContent) MatchesOriginal() bool {
	return c.Entry.ID == c.Original.ID && c.Entry.SHA256 == c.Original.SHA256 && c.Entry.ByteSize == c.Original.ByteSize && c.Entry.MIMEType == c.Original.MIMEType && c.Entry.ApplicationID == c.Original.ApplicationID
}
