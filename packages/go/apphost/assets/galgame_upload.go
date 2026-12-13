package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediatools"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type UploadMember struct {
	Filename string `json:"filename"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	SHA      string `json:"content_sha256"`
}
type GalgameInspection struct {
	SHA string `json:"sha256"`
	mediatools.Inspection
}
type GalgameFile struct {
	Description
	DisplayName string             `json:"display_name"`
	CreatedAt   string             `json:"created_at"`
	UpdatedAt   string             `json:"updated_at"`
	Exists      bool               `json:"exists"`
	Inspection  *GalgameInspection `json:"inspection"`
}

var uploadRequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var uploadSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)
var uploadMIME = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)

// GalgameManifest preserves the original typed manifest field order and UTF-8
// JSON spelling. Its digest is independent of file-system paths and sessions.
func GalgameManifest(members []UploadMember) ([]byte, string, error) {
	if len(members) < 1 || len(members) > 500 {
		return nil, "", fault.New(422, "invalid_upload_count", "每次请选择 1 到 500 个文件")
	}
	var raw bytes.Buffer
	raw.WriteString(`{"files":[`)
	quote := func(value string) error {
		body, err := jsonio.PythonJSONCompact(value)
		if err == nil {
			raw.Write(body)
		}
		return err
	}
	for i, m := range members {
		control := strings.ContainsFunc(m.Filename, func(r rune) bool { return r < 32 })
		if !utf8.ValidString(m.Filename) || !utf8.ValidString(m.MIME) || m.Filename == "" || m.Filename == "." || utf8.RuneCountInString(m.Filename) > 255 || filepath.Base(m.Filename) != m.Filename || strings.ContainsAny(m.Filename, "/\\") || control || !uploadMIME.MatchString(m.MIME) || m.Bytes < 1 || !uploadSHA.MatchString(m.SHA) {
			return nil, "", fault.New(422, "invalid_file_content", "文件描述无效")
		}
		if i > 0 {
			raw.WriteByte(',')
		}
		raw.WriteString(`{"filename":`)
		if err := quote(m.Filename); err != nil {
			return nil, "", err
		}
		raw.WriteString(`,"mime_type":`)
		if err := quote(m.MIME); err != nil {
			return nil, "", err
		}
		raw.WriteString(`,"byte_size":`)
		raw.WriteString(strconv.FormatInt(m.Bytes, 10))
		raw.WriteString(`,"content_sha256":`)
		if err := quote(m.SHA); err != nil {
			return nil, "", err
		}
		raw.WriteByte('}')
	}
	raw.WriteString(`]}`)
	body := raw.Bytes()
	if len(body) > 512<<10 {
		return nil, "", fault.New(413, "upload_manifest_too_large", "素材批次描述超过大小限制")
	}
	sum := sha256.Sum256(body)
	return bytes.Clone(body), hex.EncodeToString(sum[:]), nil
}

type galgameUploadStage struct {
	Keys  []string
	State string
}

func requireGalgameUploadWrite(result sql.Result, err error) error {
	return sqlite.RequireOne(result, err, fault.New(503, "upload_unconfirmed", "素材上传记录未能完整写入"))
}

func uploadScope(owner, project, request, fingerprint string) error {
	if !segment(owner) || !referenceID.MatchString(project) || !uploadRequestID.MatchString(request) || !uploadSHA.MatchString(fingerprint) {
		return fault.New(422, "validation_error", "素材上传范围无效")
	}
	return nil
}
func galgameReceipt(ctx context.Context, q rowQuery, owner, project, request, fingerprint string) ([]GalgameFile, bool, error) {
	var originalProject, originalFingerprint, raw string
	err := q.QueryRowContext(ctx, "SELECT project_id,fingerprint,result FROM asset_galgame_upload_receipts WHERE owner_user_id=? AND request_id=?", owner, request).Scan(&originalProject, &originalFingerprint, &raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if originalProject != project || originalFingerprint != fingerprint {
		return nil, false, referenceError("request_id_conflict", "同一请求标识不能更换内容")
	}
	var result []GalgameFile
	if json.Unmarshal([]byte(raw), &result) != nil || len(result) < 1 || len(result) > 500 {
		return nil, true, fault.New(503, "upload_unconfirmed", "素材上传回执不可读，原记录未修改")
	}
	seen := map[string]bool{}
	for _, file := range result {
		valid := referenceID.MatchString(file.ID) && !seen[file.ID] && file.ByteSize > 0 && file.Revision == 0 && file.Inspection != nil && uploadSHA.MatchString(file.Inspection.SHA) && uploadMIME.MatchString(file.MIMEType) && file.OriginalFilename != "" && utf8.RuneCountInString(file.OriginalFilename) <= 255 && filepath.Base(file.OriginalFilename) == file.OriginalFilename && !strings.ContainsAny(file.OriginalFilename, "\\\x00\r\n") && file.CreatedAt != "" && file.UpdatedAt != ""
		if valid {
			for _, number := range []*int64{file.Inspection.Width, file.Inspection.Height, file.Inspection.Duration} {
				if number != nil && *number < 0 {
					valid = false
				}
			}
		}
		if !valid {
			return nil, true, fault.New(503, "upload_unconfirmed", "素材上传回执无效，原记录未修改")
		}
		seen[file.ID] = true
	}
	return result, true, nil
}

// FindGalgameUpload never creates a batch or repeats an upload after a lost acknowledgement.
func (s *Store) FindGalgameUpload(ctx context.Context, owner, project, request, fingerprint string) ([]GalgameFile, error) {
	if err := uploadScope(owner, project, request, fingerprint); err != nil {
		return nil, err
	}
	result, found, err := galgameReceipt(ctx, s.db, owner, project, request, fingerprint)
	if err != nil || found {
		return result, err
	}
	var priorProject, priorFingerprint, state string
	err = s.db.QueryRowContext(ctx, "SELECT project_id,fingerprint,state FROM asset_galgame_upload_stages WHERE owner_user_id=? AND request_id=?", owner, request).Scan(&priorProject, &priorFingerprint, &state)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if priorProject != project || priorFingerprint != fingerprint {
		return nil, referenceError("request_id_conflict", "同一请求标识不能更换内容")
	}
	if state == "aborted" {
		return nil, fault.New(410, "upload_aborted", "上传已撤销")
	}
	return nil, nil
}
func (s *Store) reserveGalgameUpload(ctx context.Context, owner, project, request, fingerprint string, count int) (galgameUploadStage, error) {
	var result galgameUploadStage
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, found, err := galgameReceipt(ctx, tx, owner, project, request, fingerprint); err != nil {
			return err
		} else if found {
			return fault.New(409, "upload_already_completed", "上传已完成，请读取原回执")
		}
		var priorProject, priorFingerprint, raw string
		err := tx.QueryRowContext(ctx, "SELECT project_id,fingerprint,storage_keys,state FROM asset_galgame_upload_stages WHERE owner_user_id=? AND request_id=?", owner, request).Scan(&priorProject, &priorFingerprint, &raw, &result.State)
		if err == nil {
			if priorProject != project || priorFingerprint != fingerprint {
				return referenceError("request_id_conflict", "同一请求标识不能更换内容")
			}
			if result.State == "aborted" {
				return fault.New(410, "upload_aborted", "上传已撤销")
			}
			return fault.New(503, "upload_unconfirmed", "上传结果尚未确认，不能重新提交")
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		result = galgameUploadStage{State: "open", Keys: make([]string, count)}
		directory, err := privateDirectories(s.root, "accounts", owner, "applications", "galgame-workshop", "projects", project, "assets")
		if err != nil {
			return err
		}
		for i := range result.Keys {
			for {
				key := strings.ReplaceAll(uuid.NewString(), "-", "")
				file, err := os.OpenFile(filepath.Join(directory, key), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if os.IsExist(err) {
					continue
				}
				if err != nil {
					return err
				}
				result.Keys[i] = key
				if err := file.Sync(); err != nil {
					file.Close()
					return err
				}
				if err := file.Close(); err != nil {
					return err
				}
				break
			}
		}
		parent, err := os.Open(directory)
		if err != nil {
			return err
		}
		err = parent.Sync()
		closeError := parent.Close()
		if err != nil {
			return err
		}
		if closeError != nil {
			return closeError
		}
		encoded, err := json.Marshal(result.Keys)
		if err != nil {
			return err
		}
		return requireGalgameUploadWrite(tx.ExecContext(ctx, "INSERT INTO asset_galgame_upload_stages(owner_user_id,request_id,project_id,fingerprint,storage_keys,state) VALUES(?,?,?,?,?,'open')", owner, request, project, fingerprint, string(encoded)))
	})
	if err != nil {
		var uncertain *sqlite.CommitError
		if !errors.As(err, &uncertain) {
			for _, key := range result.Keys {
				if key != "" {
					_ = s.removeOriginal(context.Background(), owner, removedAsset{Owner: owner, Key: key, Version: 2, Galgame: &project})
				}
			}
		}
	}
	return result, err
}
