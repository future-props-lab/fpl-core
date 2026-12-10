package resources

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// UploadApplication exposes only an account-owned upload's authority. Bridge
// adapters must check their own scope before forwarding any continuation; this
// does not relax the exact-application checks in Append/Finish/Abort/Status.
func (l *Library) UploadApplication(ctx context.Context, raw string) (string, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return "", fault.New(422, "validation", "上传编号无效")
	}
	id := parsed.String()
	receipt, err := l.store.Config(ctx, "upload-receipt:"+id, json.RawMessage(`null`))
	if err != nil {
		return "", err
	}
	if receipt.Revision > 0 {
		var r protocol.Resource
		if err := json.Unmarshal(receipt.Value, &r); err != nil {
			return "", err
		}
		if r.ApplicationID == "" {
			return "", fault.New(409, "invalid_upload", "上传回执归属无效")
		}
		return r.ApplicationID, nil
	}
	root, err := l.uploadRoot()
	if err != nil {
		return "", err
	}
	dir, err := privatefile.CheckRoot(filepath.Join(root, id))
	if err != nil {
		return "", fault.New(404, "not_found", "上传不存在")
	}
	data, err := privatefile.Read(filepath.Join(dir, "metadata.json"), 16<<10)
	if err != nil {
		return "", err
	}
	var metadata Upload
	if json.Unmarshal(data, &metadata) != nil || metadata.ID != id || metadata.ApplicationID == "" {
		return "", fault.New(409, "invalid_upload", "上传归属无效")
	}
	return metadata.ApplicationID, nil
}
