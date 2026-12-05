package videoexecution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/protocol"
)

type referenceData struct {
	slot      videoprovider.ReferenceSlot
	info      protocol.Resource
	data      []byte
	extension string
}

func (referenceData) Format(state fmt.State, _ rune) { fmt.Fprint(state, "<private video reference>") }
func (d *Driver) references(ctx context.Context, r protocol.Execution, prepared videoprovider.Prepared, authorize func(context.Context) error) ([]referenceData, error) {
	var result []referenceData
	var total int64
	for _, slot := range prepared.References() {
		if err := authorize(ctx); err != nil {
			return nil, err
		}
		file, info, err := d.References.Content(ctx, slot.ID)
		if err != nil {
			return nil, err
		}
		if info.ID != slot.ID || info.ApplicationID != r.ApplicationID && info.ApplicationID != "core" || !strings.HasPrefix(info.MIMEType, slot.Kind+"/") || info.ByteSize <= 0 || info.ByteSize > 45<<20 || total+info.ByteSize > 45<<20 {
			file.Close()
			return nil, fmt.Errorf("video reference ownership/type/size mismatch")
		}
		data, readErr := io.ReadAll(io.LimitReader(&contextReader{ctx, file}, info.ByteSize+1))
		closeErr := file.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) != info.ByteSize || hex.EncodeToString(sum[:]) != info.SHA256 {
			return nil, fmt.Errorf("video reference digest changed")
		}
		if err := authorize(ctx); err != nil {
			return nil, err
		}
		total += info.ByteSize
		extension := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/x-wav": ".wav", "video/mp4": ".mp4", "video/quicktime": ".mov"}[info.MIMEType]
		result = append(result, referenceData{slot: slot, info: info, data: data, extension: extension})
	}
	return result, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
