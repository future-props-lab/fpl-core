package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type Upload struct {
	RequestID, Filename, MIME, DisplayName string
	FolderID                               *string
	Data                                   []byte
	MaxBytes                               int64
}

func privateDirectories(root string, parts ...string) (string, error) {
	path := root
	for _, part := range parts {
		if !segment(part) {
			return "", fault.New(422, "validation_error", "文件存储范围无效")
		}
		parent := path
		path = filepath.Join(path, part)
		err := os.Mkdir(path, 0700)
		created := err == nil
		if err != nil && !os.IsExist(err) {
			return "", err
		}
		if _, err := privatefile.CheckRoot(path); err != nil {
			return "", err
		}
		if created {
			directory, err := os.Open(parent)
			if err != nil {
				return "", err
			}
			err = directory.Sync()
			closeError := directory.Close()
			if err != nil {
				return "", err
			}
			if closeError != nil {
				return "", closeError
			}
		}
	}
	return path, nil
}

// publishFile never overwrites a reserved path. A retained orphan can only be reused for identical bytes.
func publishFile(path string, data []byte) error {
	verify := func() error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
			return fault.New(409, "upload_file_conflict", "预留文件路径已有不同内容")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		actual, err := file.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, actual) {
			return fault.New(409, "upload_file_conflict", "预留文件在核对前发生变化")
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if !bytes.Equal(hash.Sum(nil), sum[:]) {
			return fault.New(409, "upload_file_conflict", "预留文件路径已有不同内容")
		}
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		return verify()
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); err != nil && !os.IsExist(err) {
		return err
	}
	if err := verify(); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// UploadLibrary commits metadata and its idempotency receipt together; a lost COMMIT acknowledgement never deletes the original.
func (s *Store) UploadLibrary(ctx context.Context, owner string, input Upload) (File, error) {
	var result File
	if !segment(owner) || !segment(input.RequestID) || len(input.RequestID) > 128 {
		return result, fault.New(422, "validation_error", "上传账号范围或操作编号无效")
	}
	info, data, err := mediafile.Validate(input.Filename, input.MIME, input.Data, input.MaxBytes)
	if err != nil {
		return result, err
	}
	name := input.DisplayName
	if name == "" {
		name = info.Filename
	}
	name, err = cleanName(name, 255)
	if err != nil {
		return result, err
	}
	name = displayName(name, info.Filename)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	raw, err := jsonio.PythonJSONCompact(map[string]any{"filename": info.Filename, "display_name": name, "mime_type": info.MIME, "sha256": sha, "byte_size": info.Bytes, "folder_id": input.FolderID})
	if err != nil {
		return result, err
	}
	sum = sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(sum[:])
	receiptID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("asset-upload\x00"+owner+"\x00"+input.RequestID)).String()
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var previous, body string
		err := tx.QueryRowContext(ctx, "SELECT fingerprint,result FROM asset_upload_receipts WHERE owner_user_id=? AND id=?", owner, receiptID).Scan(&previous, &body)
		if err == nil {
			if previous != fingerprint {
				return fault.New(409, "idempotency_conflict", "同一上传编号不能用于不同文件或元数据")
			}
			return json.Unmarshal([]byte(body), &result)
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := validateFolder(ctx, tx, owner, input.FolderID); err != nil {
			return err
		}
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("uploaded-asset\x00"+receiptID)).String()
		key := uuid.NewSHA1(uuid.NameSpaceURL, []byte("uploaded-blob\x00"+receiptID)).String()
		directory, err := privateDirectories(s.root, "accounts", owner, "library", "assets")
		if err != nil {
			return err
		}
		if err := publishFile(filepath.Join(directory, key), data); err != nil {
			return err
		}
		stamp := now()
		a := Asset{ID: id, OwnerID: owner, OriginalFilename: info.Filename, DisplayName: name, StorageKey: key, StorageVersion: 2, Kind: info.Kind, MIMEType: info.MIME, ByteSize: info.Bytes, CreatedAt: stamp, UpdatedAt: stamp}
		if input.FolderID != nil {
			a.FolderID = sql.NullString{String: *input.FolderID, Valid: true}
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO visual_assets(id,owner_user_id,folder_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,2,?,?,?,0,?,?)", id, owner, input.FolderID, info.Filename, name, key, info.Kind, info.MIME, info.Bytes, stamp, stamp)
		if err != nil {
			return err
		}
		result = a.File()
		bodyBytes, err := json.Marshal(result)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO asset_upload_receipts(id,owner_user_id,fingerprint,asset_id,result,created_at) VALUES(?,?,?,?,?,?)", receiptID, owner, fingerprint, id, string(bodyBytes), stamp)
		return err
	})
	return result, err
}
