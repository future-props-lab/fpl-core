package sourcebusiness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
)

type ManifestEntry struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}
type Manifest struct {
	Files    map[string]ManifestEntry `json:"files"`
	Symlinks map[string]string        `json:"symlinks"`
}

// ReadManifest verifies the supplied complete metadata evidence and held file
// version. It grants no content access or account membership. Unlike private
// account state, the manifest's containing directory need not be mode 0700.
func ReadManifest(ctx context.Context, evidence FileEvidence) (Manifest, error) {
	var out Manifest
	if evidence.Bytes < 1 || evidence.Bytes > 64<<20 {
		return out, ErrUnverified
	}
	held, e := openSource(evidence, false)
	if e != nil {
		return out, e
	}
	defer held.f.Close()
	var raw bytes.Buffer
	if e = held.copy(ctx, &raw, evidence); e != nil {
		return out, e
	}
	d := json.NewDecoder(bytes.NewReader(raw.Bytes()))
	d.UseNumber()
	if uniqueJSON(d, 0) != nil {
		return out, ErrUnverified
	}
	if _, e = d.Token(); e != io.EOF {
		return out, ErrUnverified
	}
	if decodeStrict(raw.Bytes(), &out) != nil || out.Files == nil {
		return out, ErrUnverified
	}
	if e = held.check(); e != nil {
		return out, e
	}
	return out, ctx.Err()
}
