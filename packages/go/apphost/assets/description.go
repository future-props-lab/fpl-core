package assets

// Description is public metadata. It never contains a private path or owner identifier.
type Description struct {
	ID               string `json:"id"`
	OriginalFilename string `json:"original_filename"`
	MIMEType         string `json:"mime_type"`
	Kind             string `json:"media_kind"`
	ByteSize         int64  `json:"byte_size"`
	Revision         int64  `json:"revision"`
}

func (a Asset) Description() Description {
	return Description{a.ID, a.OriginalFilename, a.MIMEType, a.Kind, a.ByteSize, a.Revision}
}
