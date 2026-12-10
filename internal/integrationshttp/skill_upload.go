// Package integrationshttp holds shared HTTP framing, separate from integration
// use cases, storage and application identity.
package integrationshttp

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/integrations/skillarchive"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const SkillRequestLimit = skillarchive.ArchiveLimit + (1 << 20)

type SkillUpload struct {
	Metadata protocol.SkillUploadMetadata
	File     *os.File
	Bytes    int64
}

func (s *SkillUpload) Close() error {
	if s.File == nil {
		return nil
	}
	return errors.Join(s.File.Close(), os.Remove(s.File.Name()))
}
func invalidForm() error { return fault.New(422, "invalid_skill_upload", "Skill 上传表单无效") }
func ReadSkillUpload(w http.ResponseWriter, r *http.Request, id string) (_ *SkillUpload, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, SkillRequestLimit)
	form, err := r.MultipartReader()
	if err != nil {
		return nil, invalidForm()
	}
	out := &SkillUpload{Metadata: protocol.SkillUploadMetadata{ID: id, Enabled: false, Tags: []string{}}}
	defer func() {
		if err != nil {
			out.Close()
		}
	}()
	seen := map[string]bool{}
	for count := 0; ; count++ {
		part, e := form.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, formError(e)
		}
		if count >= 16 {
			part.Close()
			return nil, invalidForm()
		}
		name := part.FormName()
		if name == "file" {
			_, params, e := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			if e != nil {
				part.Close()
				return nil, invalidForm()
			}
			if _, ok := params["filename"]; !ok || out.File != nil {
				part.Close()
				return nil, invalidForm()
			}
			out.File, e = os.CreateTemp("", "fpl-skill-upload-*")
			if e != nil {
				part.Close()
				return nil, e
			}
			out.Bytes, e = io.Copy(out.File, io.LimitReader(part, skillarchive.ArchiveLimit+1))
			part.Close()
			if e != nil {
				return nil, formError(e)
			}
			if out.Bytes > skillarchive.ArchiveLimit {
				return nil, fault.New(413, "skill_capacity", "Skill ZIP 超过 20 MiB")
			}
			continue
		}
		if part.FileName() != "" {
			part.Close()
			return nil, invalidForm()
		}
		value, e := io.ReadAll(io.LimitReader(part, (64<<10)+1))
		part.Close()
		if e != nil {
			return nil, formError(e)
		}
		if len(value) > 64<<10 {
			return nil, invalidForm()
		}
		if name == "tags" && id == "" {
			out.Metadata.Tags = append(out.Metadata.Tags, string(value))
			if len(out.Metadata.Tags) > 12 {
				return nil, invalidForm()
			}
			continue
		}
		if (name == "enabled" && id == "") || (name == "expected_revision" && id != "") {
			if seen[name] {
				return nil, invalidForm()
			}
			seen[name] = true
			if name == "enabled" {
				switch strings.ToLower(string(value)) {
				case "true", "1", "yes", "y", "on", "t":
					out.Metadata.Enabled = true
				case "false", "0", "no", "n", "off", "f":
					out.Metadata.Enabled = false
				default:
					return nil, invalidForm()
				}
			} else {
				revision, e := strconv.ParseInt(string(value), 10, 64)
				if e != nil || revision < 0 {
					return nil, invalidForm()
				}
				out.Metadata.ExpectedRevision = &revision
			}
		}
	}
	if out.File == nil || (id != "" && out.Metadata.ExpectedRevision == nil) {
		return nil, invalidForm()
	}
	if _, err = out.File.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return out, nil
}
func formError(err error) error {
	var capacity *http.MaxBytesError
	if errors.As(err, &capacity) {
		return fault.New(413, "skill_capacity", "Skill 请求超过大小限制")
	}
	return err
}
