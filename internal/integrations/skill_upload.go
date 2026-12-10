package integrations

import (
	"context"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/internal/integrations/skillarchive"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type PreparedSkill interface {
	Commit(context.Context) (map[string]any, error)
	Close() error
}
type SkillUploadRepository interface {
	PrepareSkill(context.Context, protocol.SkillUploadMetadata, skillarchive.Plan) (PreparedSkill, error)
}
type SkillUploads struct {
	Repository SkillUploadRepository
	Authorize  func(context.Context) error
}

// Upload keeps expensive parsing/filesystem preparation outside the SQL write
// transaction. A fresh authorization check gates publication; no write retries.
func (s SkillUploads) Upload(ctx context.Context, q protocol.SkillUploadMetadata, source io.ReaderAt, size int64) (json.RawMessage, error) {
	if q.ID != "" && (q.ExpectedRevision == nil || *q.ExpectedRevision < 0 || len(q.ID) > 200) {
		return nil, invalid()
	}
	if q.ID == "" && q.ExpectedRevision != nil {
		return nil, invalid()
	}
	if q.Tags == nil {
		q.Tags = []string{}
	}
	raw, err := json.Marshal(map[string]any{"tags": q.Tags})
	if err != nil {
		return nil, err
	}
	var tags struct {
		Tags []string `json:"tags"`
	}
	if err = normalizeBody("SkillTagsIn", raw, &tags); err != nil {
		return nil, err
	}
	q.Tags = cleanTags(tags.Tags)
	if s.Authorize != nil {
		if err = s.Authorize(ctx); err != nil {
			return nil, err
		}
	}
	plan, err := skillarchive.Inspect(ctx, source, size)
	if err != nil {
		return nil, err
	}
	prepared, err := s.Repository.PrepareSkill(ctx, q, plan)
	if err != nil {
		return nil, err
	}
	defer prepared.Close()
	if s.Authorize != nil {
		if err = s.Authorize(ctx); err != nil {
			return nil, err
		}
	}
	out, err := prepared.Commit(ctx)
	if err != nil {
		return nil, err
	}
	if s.Authorize != nil {
		if err = s.Authorize(ctx); err != nil {
			return nil, err
		}
	}
	bundle, err := mutationContracts()
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return bundle.Project("SkillOut", value)
}
