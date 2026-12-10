// Package dispatch stores an application's durable intent and Core task link.
// Core remains the authority for execution and provider results.
package dispatch

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

//go:embed migrations.json
var migrations []byte

func Migrations() []sqlite.Migration {
	var result []sqlite.Migration
	if err := json.Unmarshal(migrations, &result); err != nil {
		panic(err)
	}
	return result
}

type Input struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"byte_size"`
	Name   string `json:"name"`
	MIME   string `json:"mime_type"`
}
type Envelope struct {
	Schema     int                `json:"schema_version"`
	Request    protocol.Execution `json:"request"`
	Input      Input              `json:"input"`
	ResourceID string             `json:"resource_id"`
	Value      json.RawMessage    `json:"value"`
}
type Record struct {
	ID, Owner, Fingerprint, Status, TaskID string
	Envelope                               Envelope
	Legacy                                 json.RawMessage
}
type Store struct {
	db     *sql.DB
	ownsDB bool
}

func Initialize(ctx context.Context, root string) error {
	db, err := sqlite.Create(ctx, filepath.Join(root, "core-dispatch.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	return sqlite.Apply(ctx, db, "core-dispatch", Migrations())
}
func Open(ctx context.Context, root string) (*Store, error) {
	db, err := sqlite.Open(ctx, filepath.Join(root, "core-dispatch.db"), false)
	if err != nil {
		return nil, err
	}
	if err := sqlite.Check(ctx, db, "core-dispatch", Migrations()); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, ownsDB: true}, nil
}
func (s *Store) Close() error {
	if !s.ownsDB {
		return nil
	}
	return s.db.Close()
}

// Attach uses a caller-owned service database whose explicit registry includes
// Migrations. It verifies this component's recorded prefix without creating or
// upgrading tables, and Close does not close the borrowed database.
func Attach(ctx context.Context, db *sql.DB, service string) (*Store, error) {
	if db == nil || service == "" {
		return nil, fmt.Errorf("需要已登记的调用存储")
	}
	rows, err := db.QueryContext(ctx, "SELECT version,checksum FROM _fpl_service_schema WHERE service=? ORDER BY position", service)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	wanted := Migrations()
	index := 0
	for rows.Next() {
		var id, checksum string
		if err := rows.Scan(&id, &checksum); err != nil {
			return nil, err
		}
		known := false
		for _, m := range wanted {
			if id == m.ID {
				known = true
				break
			}
		}
		if !known {
			continue
		}
		if index >= len(wanted) || id != wanted[index].ID || checksum != wanted[index].Checksum() {
			return nil, fmt.Errorf("调用组件迁移登记漂移")
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if index != len(wanted) {
		return nil, fmt.Errorf("调用组件尚未显式初始化")
	}
	return &Store{db: db}, nil
}
func read(row *sql.Row) (Record, error) {
	var result Record
	var task, body sql.NullString
	err := row.Scan(&result.ID, &result.Owner, &result.Fingerprint, &result.Status, &task, &body)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "调用回执不存在")
	}
	if err != nil {
		return result, err
	}
	result.TaskID = task.String
	if body.Valid && body.String != "null" {
		var header struct {
			Schema int `json:"schema_version"`
		}
		if !json.Valid([]byte(body.String)) {
			return result, fmt.Errorf("调用回执内容不可读")
		}
		if json.Unmarshal([]byte(body.String), &header) != nil || header.Schema != 2 {
			result.Legacy = json.RawMessage(body.String)
		} else {
			decoder := json.NewDecoder(strings.NewReader(body.String))
			decoder.UseNumber()
			if err := decoder.Decode(&result.Envelope); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}
func (s *Store) Get(ctx context.Context, owner, id string) (Record, error) {
	return read(s.db.QueryRowContext(ctx, "SELECT * FROM dispatch WHERE id=? AND owner=?", id, owner))
}
func (s *Store) Admit(ctx context.Context, owner, id, fingerprint string, envelope Envelope) (Record, bool, error) {
	var result Record
	var created bool
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		result, created, err = AdmitTx(ctx, tx, owner, id, fingerprint, envelope)
		return err
	})
	return result, created, err
}

// AdmitTx joins a provider transaction so its exact input and local job state
// can be committed together before any resource upload or execution call.
func AdmitTx(ctx context.Context, tx *sql.Tx, owner, id, fingerprint string, envelope Envelope) (Record, bool, error) {
	var result Record
	created := false
	if owner == "" || id == "" || len(id) > 128 || len(fingerprint) != 64 {
		return result, false, fault.New(422, "validation_error", "调用范围或请求摘要无效")
	}
	envelope.Schema = 2
	err := func() error {
		var err error
		result, err = read(tx.QueryRowContext(ctx, "SELECT * FROM dispatch WHERE id=?", id))
		if err == nil {
			if result.Owner != owner || result.Fingerprint != fingerprint {
				return fault.New(409, "idempotency_conflict", "调用编号已用于其他账号或输入")
			}
			return nil
		}
		var absent *fault.Error
		if !errors.As(err, &absent) || absent.Status != 404 {
			return err
		}
		if err := envelope.Request.Normalize(); err != nil {
			return err
		}
		raw, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		written, err := tx.ExecContext(ctx, "INSERT INTO dispatch(id,owner,fingerprint,status,task_id,result) VALUES(?,?,?,'prepared',NULL,?)", id, owner, fingerprint, string(raw))
		if err := wroteOne(written, err); err != nil {
			return err
		}
		result, err = read(tx.QueryRowContext(ctx, "SELECT * FROM dispatch WHERE id=? AND owner=?", id, owner))
		if err != nil {
			return err
		}
		created = true
		return nil
	}()
	return result, created, err
}
func (s *Store) update(ctx context.Context, owner, id, expected string, change func(*Record) error) (Record, error) {
	var result Record
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		result, err = read(tx.QueryRowContext(ctx, "SELECT * FROM dispatch WHERE id=? AND owner=?", id, owner))
		if err != nil {
			return err
		}
		if result.Envelope.Schema != 2 {
			return fault.New(409, "legacy_dispatch_requires_reconcile", "旧调用回执需要显式核对，不会自动重新提交")
		}
		if result.Status != expected {
			return fault.New(409, "revision_conflict", "调用阶段已更新，请读取原回执")
		}
		if err := change(&result); err != nil {
			return err
		}
		raw, err := json.Marshal(result.Envelope)
		if err != nil {
			return err
		}
		var task any
		if result.TaskID != "" {
			task = result.TaskID
		}
		written, err := tx.ExecContext(ctx, "UPDATE dispatch SET status=?,task_id=?,result=? WHERE id=? AND owner=? AND status=?", result.Status, task, string(raw), id, owner, expected)
		return wroteOne(written, err)
	})
	return result, err
}
func (s *Store) BeginUpload(ctx context.Context, owner, id string) (Record, error) {
	return s.update(ctx, owner, id, "prepared", func(r *Record) error {
		if r.Envelope.Input.Bytes <= 0 || r.Envelope.ResourceID != "" {
			return fmt.Errorf("上传阶段与回执不匹配")
		}
		r.Status = "uploading"
		return nil
	})
}
func (s *Store) BindResource(ctx context.Context, owner, id string, resource protocol.Resource) (Record, error) {
	return s.update(ctx, owner, id, "uploading", func(r *Record) error {
		in := r.Envelope.Input
		if resource.ID == "" || resource.ApplicationID != r.Envelope.Request.ApplicationID || resource.SHA256 != in.SHA256 || resource.ByteSize != in.Bytes || resource.Name != in.Name || resource.MIMEType != in.MIME {
			return fault.New(409, "upload_conflict", "输入资源回执与原内容不匹配")
		}
		r.Envelope.ResourceID = resource.ID
		r.Envelope.Request.ResourceIDs = []string{resource.ID}
		r.Status = "prepared"
		return nil
	})
}
func (s *Store) BeginSubmit(ctx context.Context, owner, id string) (Record, error) {
	return s.update(ctx, owner, id, "prepared", func(r *Record) error {
		if r.Envelope.Input.Bytes > 0 && r.Envelope.ResourceID == "" {
			return fault.New(409, "upload_incomplete", "输入上传尚未确认")
		}
		r.Status = "sending"
		return nil
	})
}
func (s *Store) BindTask(ctx context.Context, owner, id string, task protocol.Task) (Record, error) {
	return s.bindTask(ctx, owner, id, "sending", task)
}

// bindTask accepts a prepared row only for a positively observed original task.
// This records evidence; it never grants permission to send a request.
func (s *Store) bindTask(ctx context.Context, owner, id, expected string, task protocol.Task) (Record, error) {
	return s.update(ctx, owner, id, expected, func(r *Record) error {
		request := r.Envelope.Request
		if task.ID == "" || task.Request.ApplicationID != request.ApplicationID || task.Request.RequestID != request.RequestID || task.Request.SessionID != request.SessionID {
			return fault.New(409, "dispatch_scope_conflict", "Core 任务回执与当前调用不匹配")
		}
		if request.ConnectionID == "" {
			request.ConnectionID = task.Request.ConnectionID
		}
		if request.Model == "" {
			request.Model = task.Request.Model
		}
		if request.Kind == "model" && task.Request.Kind == "local" {
			request.Kind = "local"
		}
		actual := task.Request
		if err := actual.Normalize(); err != nil {
			return err
		}
		wanted, err := jsonio.PythonJSONCompact(request)
		if err != nil {
			return err
		}
		received, err := jsonio.PythonJSONCompact(actual)
		if err != nil {
			return err
		}
		if !bytes.Equal(wanted, received) {
			return fault.New(409, "dispatch_scope_conflict", "Core 任务内容与原调用不匹配")
		}
		r.TaskID = task.ID
		r.Status = "bound"
		return nil
	})
}
func (s *Store) Complete(ctx context.Context, owner, id string, value json.RawMessage) (Record, error) {
	return s.update(ctx, owner, id, "bound", func(r *Record) error {
		if !json.Valid(value) {
			return fmt.Errorf("调用结果无效")
		}
		r.Envelope.Value = value
		r.Status = "completed"
		return nil
	})
}

func wroteOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fault.New(503, "dispatch_write_unconfirmed", "调用阶段没有完整写入，不会发起外部操作")
	}
	return nil
}
