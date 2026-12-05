package httpguard

import (
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// UploadPart streams one named multipart field without writing request data to
// disk or normalizing away a caller's unsafe filename. The caller limits the
// whole request and file bytes, and owns the returned part.
func UploadPart(r *http.Request, field string) (*multipart.Part, string, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, "", fault.New(422, "validation", "需要 multipart 上传文件")
	}
	for range 8 {
		part, err := reader.NextPart()
		if err != nil {
			return nil, "", fault.New(422, "validation", "上传文件缺失或格式损坏")
		}
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			part.Close()
			return nil, "", fault.New(422, "validation", "上传文件描述无效")
		}
		if params["name"] == field {
			if name, ok := params["filename"]; ok {
				if name == "" {
					name = "import"
				}
				return part, name, nil
			}
		}
		part.Close()
	}
	return nil, "", fault.New(422, "validation", "上传字段超过限制")
}
