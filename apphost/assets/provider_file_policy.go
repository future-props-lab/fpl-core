package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"unicode/utf8"
)

type FileMutationOperation uint8

const (
	RenameFile FileMutationOperation = iota + 1
	RemoveFile
)

// FileMutationSpec is a label/delete operation, never business metadata or a
// second revision authority. Asset.Revision/StorageVersion are not advanced.
type FileMutationSpec struct {
	Operation   FileMutationOperation
	DisplayName *string
}

// FileMutationPolicy callbacks must be local, deterministic and read-only.
// Use only supplied facts while the Assets transaction is active; do not
// retain facts, query another database, do remote I/O or write source state.
type FileMutationPolicy interface {
	ReferencePolicy
	FileMutation(ReferenceChange) (FileMutationSpec, error)
	ValidateFileMutation(context.Context, FileMutationFacts, ReferenceChange, Asset) error
}
type FileProjection struct {
	ResourceRevision int64
	Deleted          bool
	PendingExisting  int64
}
type FileWriteReceipt struct {
	ProjectID string
	Result    json.RawMessage
}

// Facts are bound to this owner's service and current Assets transaction. They
// expose no SQL handle and cannot select another owner or provider database.
type FileMutationFacts interface {
	Projection(context.Context, string, string) (FileProjection, error)
	WriteReceipt(context.Context, ProjectScope, string) (FileWriteReceipt, error)
}
type fileMutationFacts struct {
	tx             *sql.Tx
	owner, service string
}

func (f fileMutationFacts) Projection(ctx context.Context, kind, id string) (FileProjection, error) {
	var p FileProjection
	var set string
	if !referenceID.MatchString(kind) || !referenceID.MatchString(id) {
		return p, referenceError("reference_policy_required", "引用范围无效")
	}
	e := f.tx.QueryRowContext(ctx, "SELECT id,resource_revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND resource_kind=? AND resource_id=?", f.owner, f.service, kind, id).Scan(&set, &p.ResourceRevision, &p.Deleted)
	if e != nil {
		return p, e
	}
	e = f.tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND service_id=? AND reference_set_id=? AND state='prepared' AND expected_resource_revision>=0", f.owner, f.service, set).Scan(&p.PendingExisting)
	return p, e
}
func (f fileMutationFacts) WriteReceipt(ctx context.Context, scope ProjectScope, request string) (FileWriteReceipt, error) {
	var out FileWriteReceipt
	table := ""
	// These names select ledgers owned by this component, not provider rules.
	switch {
	case scope == VideoProject && f.service == "video":
		table = "asset_video_file_write_receipts"
	case scope == MotionProject && f.service == "motion":
		table = "asset_motion_file_write_receipts"
	case scope == GalgameProject && f.service == "galgame":
		table = "asset_galgame_upload_receipts"
	}
	if table == "" || !referenceID.MatchString(request) {
		return out, referenceError("reference_policy_required", "原件回执范围无效")
	}
	var raw string
	e := f.tx.QueryRowContext(ctx, "SELECT project_id,result FROM "+table+" WHERE owner_user_id=? AND request_id=?", f.owner, request).Scan(&out.ProjectID, &raw)
	if e != nil {
		return out, e
	}
	if len(raw) > 2<<20 || !json.Valid([]byte(raw)) {
		return out, referenceError("reference_policy_required", "原件回执不可读")
	}
	out.Result = json.RawMessage(raw)
	return out, nil
}
func (s *Store) providerFileCommand(service string, change ReferenceChange) (ReferenceChange, FileMutationSpec, FileMutationPolicy, error) {
	invalid := func() (ReferenceChange, FileMutationSpec, FileMutationPolicy, error) {
		return change, FileMutationSpec{}, nil, referenceError("reference_policy_required", "提供方文件策略不可用")
	}
	p, ok := s.policies[service].(FileMutationPolicy)
	if !ok || !providerFileKind(change.Kind) {
		return invalid()
	}
	c, e := s.canonicalReference(service, change)
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	keys := make([]string, 0, len(c.ProviderFields))
	for key := range c.ProviderFields {
		keys = append(keys, key)
	}
	c, e = CanonicalProviderFileReference(c, keys)
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	if len(c.ProviderFields) == 0 || c.Expected < 0 || len(c.Assets) > 0 || c.MetadataAssets != nil || c.CarriedAssets != nil || c.FileMutation != nil || c.ProjectRemoval != nil || !slices.Contains(p.ResourceKinds(), c.Kind) {
		return invalid()
	}
	// Parse through the owning policy as well: new commands and frozen replay
	// must admit exactly the same extension keys and field types.
	raw, e := json.Marshal(c)
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	parsed, e := p.Parse(raw)
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	parsed, e = s.canonicalReference(service, parsed)
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	before, e := c.Digest()
	if e != nil {
		return c, FileMutationSpec{}, p, e
	}
	after, e := parsed.Digest()
	if e != nil || before != after {
		return invalid()
	}
	spec, e := p.FileMutation(c)
	if e != nil {
		return c, spec, p, e
	}
	if c.Kind == "file-name" {
		if spec.Operation != RenameFile || spec.DisplayName == nil || !utf8.ValidString(*spec.DisplayName) || utf8.RuneCountInString(*spec.DisplayName) < 1 || utf8.RuneCountInString(*spec.DisplayName) > 255 {
			return invalid()
		}
		name := *spec.DisplayName
		spec.DisplayName = &name
	} else if spec.Operation != RemoveFile || spec.DisplayName != nil {
		return invalid()
	}
	return c, spec, p, nil
}
func (s *Store) restoreProviderFileIntent(service, id string, intent refIntent, raw []byte) (ReferenceChange, FileMutationSpec, error) {
	var receipt ReferenceReceipt
	if e := json.Unmarshal(raw, &receipt); e != nil {
		return ReferenceChange{}, FileMutationSpec{}, e
	}
	if receipt.IntentID != id || receipt.State != "prepared" || receipt.Revision < 1 || receipt.ResourceRevision != nil || receipt.Metadata != nil || receipt.UnavailableAssets != nil || receipt.FileMutation != nil || receipt.ProjectRemoval != nil {
		return ReferenceChange{}, FileMutationSpec{}, referenceError("reference_policy_required", "原件准备回执无效")
	}
	c := ReferenceChange{RequestID: intent.RequestID, Kind: intent.Kind, ResourceID: intent.ResourceID, Expected: intent.Expected, Assets: []string{}, ProviderFields: receipt.ProviderFields}
	c, spec, _, e := s.providerFileCommand(service, c)
	if e != nil {
		return c, spec, e
	}
	digest, e := c.Digest()
	if e != nil {
		return c, spec, e
	}
	if digest != intent.Digest {
		return c, spec, referenceError("reference_policy_required", "原件准备范围与原摘要不符")
	}
	if intent.CommittedResult.Valid && intent.AbortedResult.Valid {
		return c, spec, referenceError("reference_policy_required", "原件结果回执冲突")
	}
	for _, saved := range []struct {
		raw    sql.NullString
		commit bool
	}{{intent.CommittedResult, true}, {intent.AbortedResult, false}} {
		if !saved.raw.Valid {
			continue
		}
		var result ReferenceReceipt
		if json.Unmarshal([]byte(saved.raw.String), &result) != nil || result.IntentID != id || result.Revision <= receipt.Revision || len(result.ProviderFields) > 0 || result.Metadata != nil || result.UnavailableAssets != nil || result.FileMutation != nil || result.ProjectRemoval != nil {
			return c, spec, referenceError("reference_policy_required", "原件结果回执无效")
		}
		if saved.commit {
			if !intent.CommittedRevision.Valid || !intent.CommittedDeleted.Valid || result.ResourceRevision == nil || *result.ResourceRevision != intent.CommittedRevision.Int64 || (result.State != "committed" && result.State != "superseded") || result.State != intent.State {
				return c, spec, referenceError("reference_policy_required", "原件提交回执不符")
			}
		} else if result.ResourceRevision != nil || (result.State != "aborted" && result.State != "superseded") || result.State != intent.State {
			return c, spec, referenceError("reference_policy_required", "原件中止回执不符")
		}
	}
	return c, spec, nil
}
