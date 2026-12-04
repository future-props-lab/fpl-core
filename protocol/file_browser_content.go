package protocol

// LibraryContent keeps the mutable display name separate from the immutable
// resource receipt used to verify downloaded bytes.
type LibraryContent struct {
	Entry    LibraryEntry `json:"entry"`
	Original Resource     `json:"original"`
}
