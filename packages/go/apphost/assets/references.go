package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/internal/dbwrite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

// ReferenceChange is the library-asset subset of the existing retention protocol.
// Project-owned files, community publication and scoped canvas/story changes use their own policies.
type ReferenceChange struct {
	ProviderFields map[string]json.RawMessage `json:"-"`
	RequestID      string                     `json:"request_id"`
	Kind           string                     `json:"resource_kind"`
	ResourceID     string                     `json:"resource_id"`
	// ScopeID is admitted only by a provider's explicit scoped selection policy.
	// It separates a per-operation retention identity from its current scope.
	ScopeID        string               `json:"scope_id,omitempty"`
	Expected       int64                `json:"expected_resource_revision"`
	Assets         []string             `json:"asset_ids"`
	CarriedAssets  *[]string            `json:"carried_asset_ids,omitempty"`
	MetadataAssets *[]string            `json:"metadata_asset_ids,omitempty"`
	FileMutation   *GalgameFileMutation `json:"galgame_file_mutation,omitempty"`
	ProjectRemoval *bool                `json:"galgame_project_removal,omitempty"`
}
type GalgameFileMutation struct {
	ProjectID   string  `json:"project_id"`
	DisplayName *string `json:"display_name"`
}
type ReferenceReceipt struct {
	ProviderFields    map[string]json.RawMessage `json:"-"`
	IntentID          string                     `json:"intent_id"`
	State             string                     `json:"state"`
	Revision          int64                      `json:"revision"`
	ResourceRevision  *int64                     `json:"resource_revision,omitempty"`
	UnavailableAssets *[]string                  `json:"unavailable_asset_ids,omitempty"`
	Metadata          *[]Description             `json:"metadata,omitempty"`
	FileMutation      *GalgameFileMutation       `json:"galgame_file_mutation,omitempty"`
	ProjectRemoval    *bool                      `json:"galgame_project_removal,omitempty"`
}

var referenceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var libraryKinds = map[string][]string{"annotation": {"project", "history", "export"}, "presentation": {"project", "history", "template", "example", "export"}, "thought": {"note", "history", "template", "publication", "knowledge-base", "sync"}}

func referenceError(code, detail string) error { return fault.New(409, code, detail) }
func (c *ReferenceChange) normalize(service string) error {
	if len(c.ProviderFields) > 0 || c.ScopeID != "" {
		return referenceError("reference_policy_required", "提供方变更扩展需要原属策略")
	}
	if c.CarriedAssets != nil {
		return fault.New(422, "reference_policy_required", "保留素材需要提供方策略")
	}
	fileChange := service == "galgame" && (c.Kind == "file-name" || c.Kind == "file-removal")
	if service == "galgame" && !fileChange && c.MetadataAssets == nil && c.ProjectRemoval == nil {
		return referenceError("reference_policy_required", "剧情变更必须声明当前素材的描述范围")
	}
	if c.ProjectRemoval != nil {
		if !*c.ProjectRemoval || service != "galgame" || c.Kind != "story" || c.Expected < 0 || len(c.Assets) != 0 || c.MetadataAssets != nil || c.FileMutation != nil {
			return fault.New(422, "invalid_reference_kind", "项目删除范围无效")
		}
		flag := true
		c.ProjectRemoval = &flag
	}
	if c.FileMutation != nil {
		m := *c.FileMutation
		if !fileChange || !referenceID.MatchString(m.ProjectID) || c.Expected < 0 || len(c.Assets) != 0 || c.MetadataAssets != nil || c.Kind == "file-removal" && m.DisplayName != nil {
			return fault.New(422, "invalid_reference_kind", "项目素材变更范围无效")
		}
		if m.DisplayName != nil {
			name := *m.DisplayName
			if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 255 {
				return fault.New(422, "validation_error", "显示名称长度无效")
			}
			m.DisplayName = &name
		}
		c.FileMutation = &m
	} else if fileChange {
		return referenceError("reference_policy_required", "项目素材变更必须声明项目范围")
	}
	if !referenceID.MatchString(c.RequestID) || !referenceID.MatchString(c.ResourceID) || c.Expected < -1 || len(c.Assets) > 10000 || !referenceKind(service, c.Kind) {
		return fault.New(422, "invalid_reference_kind", "引用变更的调用方、资源或请求编号无效")
	}
	c.Assets = slices.Clone(c.Assets)
	if c.Assets == nil {
		c.Assets = []string{}
	}
	slices.Sort(c.Assets)
	for i, id := range c.Assets {
		if !referenceID.MatchString(id) || (i > 0 && c.Assets[i-1] == id) {
			return fault.New(422, "validation_error", "素材标识无效或重复")
		}
	}
	if c.MetadataAssets != nil {
		if service != "galgame" || c.Kind != "story" || len(*c.MetadataAssets) > 10000 {
			return fault.New(422, "invalid_reference_kind", "素材描述范围与调用方不符")
		}
		ids := slices.Clone(*c.MetadataAssets)
		if ids == nil {
			ids = []string{}
		}
		slices.Sort(ids)
		for i, id := range ids {
			if !slices.Contains(c.Assets, id) || (i > 0 && ids[i-1] == id) {
				return fault.New(422, "validation_error", "素材描述必须为引用素材的不重复子集")
			}
		}
		c.MetadataAssets = &ids
	}
	return nil
}
func referenceKind(service, kind string) bool {
	return slices.Contains(libraryKinds[service], kind) || (service == "galgame" && slices.Contains([]string{"story", "file-name", "file-removal"}, kind))
}
func (c ReferenceChange) Digest() (string, error) {
	c.Assets = slices.Clone(c.Assets)
	if c.Assets == nil {
		c.Assets = []string{}
	}
	slices.Sort(c.Assets)
	if c.MetadataAssets != nil {
		ids := slices.Clone(*c.MetadataAssets)
		if ids == nil {
			ids = []string{}
		}
		slices.Sort(ids)
		c.MetadataAssets = &ids
	}
	if c.CarriedAssets != nil {
		ids := slices.Clone(*c.CarriedAssets)
		if ids == nil {
			ids = []string{}
		}
		slices.Sort(ids)
		c.CarriedAssets = &ids
	}
	value, err := providerDigestValue(c)
	if err != nil {
		return "", err
	}
	raw, err := jsonio.PythonJSONASCIICompact(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (c ReferenceChange) Canonical(service string) (ReferenceChange, error) {
	err := c.normalize(service)
	return c, err
}

// ParseLibraryChange rejects non-null extended operations instead of misinterpreting a migrated command.
func ParseLibraryChange(raw json.RawMessage) (ReferenceChange, error) {
	return ParseReferenceChange("", raw)
}

// ParseReferenceChange admits only implemented policies for this source service.
func ParseReferenceChange(service string, raw json.RawMessage) (ReferenceChange, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ReferenceChange{}, err
	}
	for key, value := range fields {
		if !slices.Contains([]string{"request_id", "resource_kind", "resource_id", "expected_resource_revision", "asset_ids"}, key) && !(service == "galgame" && (key == "metadata_asset_ids" || key == "galgame_file_mutation" || key == "galgame_project_removal")) && string(value) != "null" {
			return ReferenceChange{}, fault.New(409, "reference_policy_required", "该引用变更需要其原属业务策略恢复")
		}
	}
	var c ReferenceChange
	err := json.Unmarshal(raw, &c)
	if err == nil && c.FileMutation != nil {
		err = decodeFileMutation(fields["galgame_file_mutation"], c.FileMutation)
	}
	if err == nil && c.ProjectRemoval != nil {
		_, err = c.Canonical(service)
	}
	return c, err
}

// PreparedReference is a read-only lookup used when preparation acknowledgement was lost.
func (s *Store) PreparedReference(ctx context.Context, owner, service string, change ReferenceChange) (*ReferenceReceipt, error) {
	var err error
	change, err = s.canonicalReference(service, change)
	if err != nil {
		return nil, err
	}
	digest, err := change.Digest()
	if err != nil {
		return nil, err
	}
	var identity, prior, raw string
	err = s.db.QueryRowContext(ctx, "SELECT id,payload_sha256,prepared_result FROM asset_reference_intents WHERE owner_user_id=? AND service_id=? AND request_id=?", owner, service, change.RequestID).Scan(&identity, &prior, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if prior != digest {
		return nil, referenceError("request_id_conflict", "请求 ID 已用于不同的引用变更")
	}
	var result ReferenceReceipt
	err = json.Unmarshal([]byte(raw), &result)
	if err == nil && len(change.ProviderFields) > 0 {
		_, _, err = s.restoreProviderFileIntent(service, identity, refIntent{RequestID: change.RequestID, Kind: change.Kind, ResourceID: change.ResourceID, Expected: change.Expected, Digest: digest}, []byte(raw))
	}
	return &result, err
}
func refTime() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02 15:04:05.000000")
}

type refSet struct {
	ID                         string
	ResourceRevision, Revision int64
	Deleted                    bool
}

func readSet(ctx context.Context, tx *sql.Tx, owner, service, id string) (refSet, error) {
	var set refSet
	err := tx.QueryRowContext(ctx, "SELECT id,resource_revision,revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND id=?", owner, service, id).Scan(&set.ID, &set.ResourceRevision, &set.Revision, &set.Deleted)
	if err == sql.ErrNoRows {
		return set, fault.New(404, "not_found", "引用变更不存在")
	}
	return set, err
}

// PrepareLibraryReferences pins proposed files until a source-owned durable outcome settles them.
// Prepared pins have no expiry and are never cleared by a timer or an uncertain source error.
func (s *Store) PrepareLibraryReferences(ctx context.Context, owner, service string, change ReferenceChange) (ReferenceReceipt, error) {
	if len(change.ProviderFields) > 0 || providerFileKind(change.Kind) || service == "galgame" || change.FileMutation != nil || change.ProjectRemoval != nil || (change.MetadataAssets != nil || change.CarriedAssets != nil) && s.policies[service] == nil {
		return ReferenceReceipt{}, referenceError("reference_policy_required", "项目剧情必须使用剧情素材策略")
	}
	return s.prepareReferences(ctx, owner, service, change)
}
func (s *Store) prepareReferences(ctx context.Context, owner, service string, change ReferenceChange) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	if owner == "" {
		return result, fault.New(403, "forbidden", "需要资源所有者")
	}
	var err error
	change, err = s.canonicalReference(service, change)
	if err != nil {
		return result, err
	}
	digest, err := change.Digest()
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var prior, raw string
		err := tx.QueryRowContext(ctx, "SELECT payload_sha256,prepared_result FROM asset_reference_intents WHERE owner_user_id=? AND service_id=? AND request_id=?", owner, service, change.RequestID).Scan(&prior, &raw)
		if err == nil {
			if prior != digest {
				return referenceError("request_id_conflict", "请求 ID 已用于不同的引用变更")
			}
			return json.Unmarshal([]byte(raw), &result)
		}
		if err != sql.ErrNoRows {
			return err
		}
		var set refSet
		err = tx.QueryRowContext(ctx, "SELECT id,resource_revision,revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND resource_kind=? AND resource_id=?", owner, service, change.Kind, change.ResourceID).Scan(&set.ID, &set.ResourceRevision, &set.Revision, &set.Deleted)
		if err == sql.ErrNoRows {
			if change.Expected != -1 {
				return referenceError("reference_projection_required", "请先导入或核验已保存资源的引用")
			}
			set = refSet{ID: uuid.NewString(), ResourceRevision: -1}
			if err := dbwrite.RequireReference(tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES(?,?,?,?,?,-1,0,0,?)", set.ID, owner, service, change.Kind, change.ResourceID, refTime())); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if set.Deleted {
			return fault.New(404, "not_found", "源资源已删除")
		}
		if service == "galgame" {
			var fenced int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND json_extract(prepared_result,'$.galgame_project_removal')=1", owner, set.ID).Scan(&fenced); err != nil {
				return err
			}
			if fenced > 0 {
				return referenceError("project_deletion_pending", "项目正在删除")
			}
		}
		if change.Expected < set.ResourceRevision {
			return referenceError("resource_revision_conflict", "源资源版本已过期")
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared'", owner, set.ID).Scan(&count); err != nil {
			return err
		}
		if count >= 128 {
			return referenceError("reference_mutations_pending", "请先恢复未完成的引用变更")
		}
		descriptions := []Description{}
		unavailable := []string{}
		available := []string{}
		policy := s.policies[service]
		selected, hasSelected := policy.(SelectedReferencePolicy)
		if change.CarriedAssets != nil && !hasSelected {
			return referenceError("reference_policy_required", "保留素材策略未连接")
		}
		facts := referenceFacts{query: tx, owner: owner, set: set.ID, expected: change.Expected}
		for _, id := range change.Assets {
			a, err := describe(ctx, tx, owner, id)
			if err == nil {
				if hasSelected && change.CarriedAssets != nil {
					err = selected.ValidateSelectedAsset(ctx, facts, change, a)
				} else if policy != nil {
					err = policy.ValidateAsset(change, a)
				} else if service == "galgame" {
					err = storyScope(a, change.ResourceID)
				} else if !isLibrary(a) {
					err = fault.New(404, "not_found", "素材不存在或不属于当前素材库")
				}
			}
			if err != nil {
				if hasSelected && change.CarriedAssets != nil && selected.CarryUnavailable(change, id, err) {
					unavailable = append(unavailable, id)
					continue
				}
				return err
			}
			available = append(available, id)
			kind, size := a.Kind, a.ByteSize
			if change.MetadataAssets != nil && slices.Contains(*change.MetadataAssets, id) {
				descriptions = append(descriptions, a.Description())
			}

			if service == "annotation" {
				if len(change.Assets) != 1 || kind != "audio" {
					return fault.New(422, "invalid_audio", "标注任务只能使用一个音频文件")
				}
				if size > 100<<20 {
					return fault.New(413, "audio_too_large", "音频不能超过 100 MiB")
				}
			}
			if service == "presentation" && !slices.Contains([]string{"image", "audio", "video"}, kind) {
				return fault.New(404, "not_found", "演示素材不存在")
			}
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_prepared_pins p JOIN asset_reference_intents i ON i.id=p.intent_id JOIN asset_reference_sets r ON r.id=i.reference_set_id WHERE p.owner_user_id=? AND p.asset_id=? AND i.state='prepared' AND r.resource_kind='file-removal'", owner, id).Scan(&count); err != nil {
				return err
			}
			if count > 0 {
				return referenceError("reference_mutations_pending", "素材正在删除")
			}
		}
		set.Revision++
		result = ReferenceReceipt{IntentID: uuid.NewString(), State: "prepared", Revision: set.Revision}
		if change.MetadataAssets != nil {
			result.Metadata = &descriptions
		}
		if change.CarriedAssets != nil {
			result.UnavailableAssets = &unavailable
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}
		now := refTime()
		if err := dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE asset_reference_sets SET revision=?,updated_at=? WHERE id=? AND owner_user_id=?", set.Revision, now, set.ID, owner)); err != nil {
			return err
		}
		if err := dbwrite.RequireReference(tx.ExecContext(ctx, "INSERT INTO asset_reference_intents(id,owner_user_id,service_id,request_id,reference_set_id,expected_resource_revision,payload_sha256,state,prepared_result,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'prepared',?,?,?)", result.IntentID, owner, service, change.RequestID, set.ID, change.Expected, digest, string(encoded), now, now)); err != nil {
			return err
		}
		for _, id := range available {
			if err := dbwrite.RequireReference(tx.ExecContext(ctx, "INSERT INTO asset_prepared_pins(intent_id,asset_id,owner_user_id) VALUES(?,?,?)", result.IntentID, id, owner)); err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

type refIntent struct {
	SetID, State                   string
	Expected                       int64
	CommittedRevision              sql.NullInt64
	CommittedDeleted               sql.NullBool
	CommittedResult, AbortedResult sql.NullString
	Kind, ResourceID               string
	FileMutation                   *GalgameFileMutation
	RequestID, Digest              string
	ProjectRemoval                 bool
	ProviderChange                 *ReferenceChange
	ProviderMutation               *FileMutationSpec
}

func (s *Store) readIntent(ctx context.Context, tx *sql.Tx, owner, service, id string) (refIntent, error) {
	if len(libraryKinds[service]) == 0 && service != "galgame" && s.policies[service] == nil {
		return refIntent{}, referenceError("reference_policy_required", "该引用变更需要其原属业务策略恢复")
	}
	var value refIntent
	var prepared string
	err := tx.QueryRowContext(ctx, "SELECT reference_set_id,state,expected_resource_revision,committed_revision,committed_deleted,committed_result,aborted_result,prepared_result,request_id,payload_sha256 FROM asset_reference_intents WHERE owner_user_id=? AND service_id=? AND id=?", owner, service, id).Scan(&value.SetID, &value.State, &value.Expected, &value.CommittedRevision, &value.CommittedDeleted, &value.CommittedResult, &value.AbortedResult, &prepared, &value.RequestID, &value.Digest)
	if err == sql.ErrNoRows {
		return value, fault.New(404, "not_found", "引用变更不存在")
	}
	if err != nil {
		return value, err
	}
	if policy := s.policies[service]; policy != nil {
		if err := tx.QueryRowContext(ctx, "SELECT resource_kind,resource_id FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND id=?", owner, service, value.SetID).Scan(&value.Kind, &value.ResourceID); err != nil {
			return value, err
		}
		if !slices.Contains(policy.ResourceKinds(), value.Kind) || !referenceID.MatchString(value.ResourceID) {
			return value, referenceError("reference_policy_required", "该引用变更需要其原属业务策略恢复")
		}
	}
	if service == "galgame" {
		if err := tx.QueryRowContext(ctx, "SELECT resource_kind,resource_id FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND id=?", owner, service, value.SetID).Scan(&value.Kind, &value.ResourceID); err != nil {
			return value, err
		}
		if !slices.Contains([]string{"story", "file-name", "file-removal"}, value.Kind) {
			return value, referenceError("reference_policy_required", "该引用变更需要其原属业务策略恢复")
		}
	}
	// SQLAlchemy's nullable JSON may contain the JSON literal null rather than SQL NULL.
	for _, field := range []*sql.NullString{&value.CommittedResult, &value.AbortedResult} {
		if field.Valid && strings.TrimSpace(field.String) == "null" {
			field.Valid = false
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(prepared), &fields); err != nil {
		return value, err
	}
	_, selectedPolicy := s.policies[service].(SelectedReferencePolicy)
	if providerFileKind(value.Kind) && service != "galgame" {
		change, spec, e := s.restoreProviderFileIntent(service, id, value, []byte(prepared))
		if e != nil {
			return value, e
		}
		value.ProviderChange = &change
		value.ProviderMutation = &spec
		return value, nil
	}
	for key := range fields {
		if !slices.Contains([]string{"intent_id", "state", "revision"}, key) && !(selectedPolicy && (key == "metadata" || key == "unavailable_asset_ids")) && !(service == "galgame" && ((value.Kind == "story" && (key == "metadata" || key == "galgame_project_removal")) || (value.Kind != "story" && key == "galgame_file_mutation"))) {
			return value, referenceError("reference_policy_required", "该引用变更需要其原属业务策略恢复")
		}
	}
	if raw, ok := fields["galgame_project_removal"]; ok {
		if service != "galgame" || value.Kind != "story" || json.Unmarshal(raw, &value.ProjectRemoval) != nil || !value.ProjectRemoval {
			return value, referenceError("reference_policy_required", "项目删除的原始范围不可读")
		}
		if _, exists := fields["metadata"]; exists {
			return value, referenceError("reference_policy_required", "项目删除范围冲突")
		}
		flag := true
		canonical, err := (ReferenceChange{RequestID: value.RequestID, Kind: "story", ResourceID: value.ResourceID, Expected: value.Expected, Assets: []string{}, ProjectRemoval: &flag}).Canonical("galgame")
		if err != nil {
			return value, err
		}
		digest, err := canonical.Digest()
		if err != nil {
			return value, err
		}
		if digest != value.Digest {
			return value, referenceError("reference_policy_required", "项目删除范围与原摘要不符")
		}
	}
	if service == "galgame" && value.Kind != "story" {
		value.FileMutation = &GalgameFileMutation{}
		if err := decodeFileMutation(fields["galgame_file_mutation"], value.FileMutation); err != nil {
			return value, err
		}
		if !referenceID.MatchString(value.FileMutation.ProjectID) || value.Kind == "file-removal" && value.FileMutation.DisplayName != nil {
			return value, referenceError("reference_policy_required", "素材变更的原始范围不可读")
		}
		canonical, err := (ReferenceChange{RequestID: value.RequestID, Kind: value.Kind, ResourceID: value.ResourceID, Expected: value.Expected, Assets: []string{}, FileMutation: value.FileMutation}).Canonical("galgame")
		if err != nil {
			return value, err
		}
		digest, err := canonical.Digest()
		if err != nil {
			return value, err
		}
		if digest != value.Digest {
			return value, referenceError("reference_policy_required", "素材变更范围与原摘要不符")
		}
	}
	return value, nil
}
func refPins(ctx context.Context, tx *sql.Tx, owner, id string, prepared bool) ([]string, error) {
	query := "SELECT asset_id FROM asset_reference_pins WHERE owner_user_id=? AND reference_set_id=? ORDER BY asset_id"
	if prepared {
		query = "SELECT asset_id FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=? ORDER BY asset_id"
	}
	rows, err := tx.QueryContext(ctx, query, owner, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}
func (s *Store) CommitReferences(ctx context.Context, owner, service, id string, revision int64, deleted bool) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		intent, err := s.readIntent(ctx, tx, owner, service, id)
		if err != nil {
			return err
		}
		if intent.CommittedResult.Valid {
			if !intent.CommittedRevision.Valid || intent.CommittedRevision.Int64 != revision || !intent.CommittedDeleted.Valid || intent.CommittedDeleted.Bool != deleted {
				return referenceError("reference_receipt_conflict", "引用提交回执与原结果不一致")
			}
			return json.Unmarshal([]byte(intent.CommittedResult.String), &result)
		}
		if intent.State == "aborted" {
			return referenceError("reference_intent_aborted", "已确认未提交的引用变更不能改为成功")
		}
		if revision <= intent.Expected {
			return fault.New(422, "invalid_resource_revision", "源提交必须推进资源版本")
		}
		if intent.ProviderMutation != nil {
			if err := s.commitProviderFile(ctx, tx, owner, service, id, intent, revision, deleted); err != nil {
				return err
			}
		}
		if intent.FileMutation != nil {
			if err := s.commitGalgameFile(ctx, tx, owner, id, intent, revision, deleted); err != nil {
				return err
			}
		}
		if intent.ProjectRemoval {
			if err := s.commitGalgameProjectRemoval(ctx, tx, owner, id, intent, revision, deleted); err != nil {
				return err
			}
		}
		set, err := readSet(ctx, tx, owner, service, intent.SetID)
		if err != nil {
			return err
		}
		desired, err := refPins(ctx, tx, owner, id, true)
		if err != nil {
			return err
		}
		if deleted && len(desired) > 0 {
			return fault.New(422, "invalid_deleted_reference", "删除资源的最终引用必须为空")
		}
		if intent.State == "superseded" && revision >= set.ResourceRevision {
			return referenceError("source_revision_conflict", "被取代的变更不能声明新的源提交")
		}
		state := "superseded"
		if set.ResourceRevision <= revision && intent.State != "superseded" {
			current, err := refPins(ctx, tx, owner, set.ID, false)
			if err != nil {
				return err
			}
			if set.ResourceRevision == revision && (!slices.Equal(current, desired) || set.Deleted != deleted) {
				return referenceError("source_revision_conflict", "同一源资源版本不能具有不同的引用")
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM asset_reference_pins WHERE owner_user_id=? AND reference_set_id=?", owner, set.ID); err != nil {
				return err
			}
			for _, asset := range desired {
				if err := dbwrite.RequireReference(tx.ExecContext(ctx, "INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)", set.ID, asset, owner)); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id IN (SELECT id FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND (expected_resource_revision<? OR ?))", owner, owner, set.ID, revision, deleted); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE asset_reference_intents SET state='superseded',updated_at=? WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND id<>? AND (expected_resource_revision<? OR ?)", refTime(), owner, set.ID, id, revision, deleted); err != nil {
				return err
			}
			set.ResourceRevision = revision
			set.Deleted = deleted
			state = "committed"
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=?", owner, id); err != nil {
			return err
		}
		set.Revision++
		result = ReferenceReceipt{IntentID: id, State: state, Revision: set.Revision, ResourceRevision: &set.ResourceRevision}
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		now := refTime()
		if err := dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE asset_reference_sets SET resource_revision=?,revision=?,deleted=?,updated_at=? WHERE owner_user_id=? AND id=?", set.ResourceRevision, set.Revision, set.Deleted, now, owner, set.ID)); err != nil {
			return err
		}
		return dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE asset_reference_intents SET state=?,committed_revision=?,committed_deleted=?,committed_result=?,updated_at=? WHERE owner_user_id=? AND service_id=? AND id=?", state, revision, deleted, string(raw), now, owner, service, id))
	})
	return result, err
}
func (s *Store) AbortReferences(ctx context.Context, owner, service, id string) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		intent, err := s.readIntent(ctx, tx, owner, service, id)
		if err != nil {
			return err
		}
		if intent.AbortedResult.Valid {
			return json.Unmarshal([]byte(intent.AbortedResult.String), &result)
		}
		if intent.CommittedResult.Valid {
			return referenceError("reference_intent_committed", "已提交的引用不能按未提交恢复")
		}
		set, err := readSet(ctx, tx, owner, service, intent.SetID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=?", owner, id); err != nil {
			return err
		}
		state := intent.State
		if state != "superseded" {
			state = "aborted"
		}
		set.Revision++
		result = ReferenceReceipt{IntentID: id, State: state, Revision: set.Revision}
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		now := refTime()
		if err := dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE asset_reference_sets SET revision=?,updated_at=? WHERE owner_user_id=? AND id=?", set.Revision, now, owner, set.ID)); err != nil {
			return err
		}
		return dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE asset_reference_intents SET state=?,aborted_result=?,updated_at=? WHERE owner_user_id=? AND service_id=? AND id=?", state, string(raw), now, owner, service, id))
	})
	return result, err
}
