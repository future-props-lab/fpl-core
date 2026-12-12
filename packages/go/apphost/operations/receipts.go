// Package operations implements application-owned operation receipts in the provider's existing table.
// It has no service discovery and never opens another application's database.
package operations

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/internal/dbwrite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type Query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Scope struct{ Owner, Kind, Resource, Request, Fingerprint string }

var fingerprintPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type fieldLimit struct {
	value   string
	maximum int
}

func validateFields(fields ...fieldLimit) error {
	for _, field := range fields {
		if utf8.RuneCountInString(field.value) < 1 || utf8.RuneCountInString(field.value) > field.maximum {
			return fault.New(422, "validation_error", "操作回执范围无效")
		}
	}
	return nil
}
func (s Scope) validate() error {
	if err := validateFields(fieldLimit{s.Owner, 128}, fieldLimit{s.Kind, 40}, fieldLimit{s.Resource, 64}, fieldLimit{s.Request, 64}); err != nil {
		return err
	}
	if !fingerprintPattern.MatchString(s.Fingerprint) {
		return fault.New(422, "validation_error", "操作请求摘要无效")
	}
	return nil
}
func conflict() error {
	return fault.New(409, "idempotency_conflict", "同一操作编号不能用于不同输入")
}

const pending = `{"__fpl_go_receipt__":{"schema_version":1,"state":"pending"}}`
const erased = `{"__fpl_go_receipt__":{"schema_version":1,"state":"erased"}}`

func isErased(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
		return false
	}
	var state struct {
		Schema int    `json:"schema_version"`
		State  string `json:"state"`
	}
	return json.Unmarshal(fields["__fpl_go_receipt__"], &state) == nil && state.Schema == 1 && state.State == "erased"
}
func erasedResult() error {
	return fault.New(410, "operation_result_erased", "此操作所属内容已永久删除，回执正文已清除")
}

func isPending(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
		return false
	}
	if value, ok := fields["state"]; ok && string(value) == `"go_pending"` {
		return true
	}
	var state struct {
		Schema int    `json:"schema_version"`
		State  string `json:"state"`
	}
	return json.Unmarshal(fields["__fpl_go_receipt__"], &state) == nil && state.Schema == 1 && state.State == "pending"
}
func Lookup(ctx context.Context, q Query, scope Scope) (json.RawMessage, bool, error) {
	if err := scope.validate(); err != nil {
		return nil, false, err
	}
	var fingerprint, result string
	err := q.QueryRowContext(ctx, "SELECT fingerprint,result FROM project_operation_receipts WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=?", scope.Owner, scope.Kind, scope.Resource, scope.Request).Scan(&fingerprint, &result)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if fingerprint != scope.Fingerprint {
		return nil, false, conflict()
	}
	decoded, decodeErr := ResolveResult(ctx, q, scope, []byte(result))
	if decodeErr != nil {
		return nil, false, decodeErr
	}
	result = string(decoded)
	if !json.Valid([]byte(result)) || bytes.Equal(bytes.TrimSpace([]byte(result)), []byte("null")) {
		return nil, false, fmt.Errorf("操作回执内容无效；没有改写原记录")
	}
	if isPending([]byte(result)) {
		return nil, false, nil
	}
	if isErased([]byte(result)) {
		return nil, false, erasedResult()
	}
	return json.RawMessage(result), true, nil
}
func stamp() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02 15:04:05.000000")
}

// Reserve binds the complete input before preparation or other reversible cross-component work.
func Reserve(ctx context.Context, db *sql.DB, scope Scope) error {
	if err := scope.validate(); err != nil {
		return err
	}
	if err := PrepareSession(ctx, db); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		var fingerprint string
		err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM project_operation_receipts WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=?", scope.Owner, scope.Kind, scope.Resource, scope.Request).Scan(&fingerprint)
		if err == nil {
			if fingerprint != scope.Fingerprint {
				return conflict()
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		inserted, err := tx.ExecContext(ctx, "INSERT INTO project_operation_receipts(owner_user_id,resource_kind,resource_id,request_id,fingerprint,result,created_at) VALUES(?,?,?,?,?,?,?)", scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint, pending, stamp())
		return dbwrite.RequireOne(inserted, err, fault.New(503, "operation_reservation_failed", "未能保留操作编号，请重试"))
	})
}

// Record joins the provider's business transaction. It never commits independently.
func Record(ctx context.Context, tx *sql.Tx, scope Scope, result any) error {
	if err := scope.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if string(raw) == "null" || isPending(raw) || isErased(raw) {
		return fmt.Errorf("操作结果不能是空值或准备标记")
	}
	var fingerprint, previous string
	err = tx.QueryRowContext(ctx, "SELECT fingerprint,result FROM project_operation_receipts WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=?", scope.Owner, scope.Kind, scope.Resource, scope.Request).Scan(&fingerprint, &previous)
	if err == sql.ErrNoRows {
		return conflict()
	}
	if err != nil {
		return err
	}
	if fingerprint != scope.Fingerprint {
		return conflict()
	}
	decoded, decodeErr := ResolveResult(ctx, tx, scope, []byte(previous))
	if decodeErr != nil {
		return decodeErr
	}
	previous = string(decoded)
	if !json.Valid([]byte(previous)) || bytes.Equal(bytes.TrimSpace([]byte(previous)), []byte("null")) {
		return fmt.Errorf("原操作回执不可读；没有覆盖")
	}
	if !isPending([]byte(previous)) {
		if isErased([]byte(previous)) {
			return erasedResult()
		}
		var before, after bytes.Buffer
		if json.Compact(&before, []byte(previous)) != nil || json.Compact(&after, raw) != nil || !bytes.Equal(before.Bytes(), after.Bytes()) {
			return fault.New(409, "operation_already_completed", "操作已经完成，请读取原回执")
		}
		return nil
	}
	stored, err := StoreSessionResult(ctx, tx, scope, raw)
	if err != nil {
		return err
	}
	update, err := tx.ExecContext(ctx, "UPDATE project_operation_receipts SET result=? WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=? AND fingerprint=?", string(stored), scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint)
	return dbwrite.RequireOne(update, err, conflict())
}

// EraseResource removes local cached results as part of the provider's explicit
// permanent-deletion transaction. It retains request identity and fingerprint,
// so a delayed retry cannot recreate the deleted content. The provider selects
// its own known local operation kinds; this is not a task/billing-ledger API.
func EraseResource(ctx context.Context, tx *sql.Tx, owner, kind, resource, exceptRequest string) error {
	if err := validateFields(fieldLimit{owner, 128}, fieldLimit{kind, 40}, fieldLimit{resource, 64}); err != nil {
		return err
	}
	where := "owner_user_id=? AND resource_kind=? AND resource_id=?"
	args := []any{erased, owner, kind, resource}
	if exceptRequest != "" {
		where += " AND request_id!=?"
		args = append(args, exceptRequest)
	}
	if err := clearSessionResource(ctx, tx, owner, kind, resource, exceptRequest); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE project_operation_receipts SET result=? WHERE "+where, args...); err != nil {
		return err
	}
	// A legacy project may legitimately have no receipts. Verify the outcome,
	// not a fixed number of rows, including when a trigger ignored one update.
	return requireCleared(ctx, tx, "SELECT EXISTS(SELECT 1 FROM project_operation_receipts WHERE result IS NOT ? AND "+where+")", args...)
}

func requireCleared(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	var remaining bool
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&remaining); err != nil {
		return err
	}
	if remaining {
		return fault.New(503, "operation_cleanup_unconfirmed", "未能完整清理操作回执")
	}
	return nil
}

// RecordErased completes the deletion's own pending receipt without retaining
// the deleted snapshot. Only that already-bound input may complete this row.
func RecordErased(ctx context.Context, tx *sql.Tx, scope Scope) error {
	if err := scope.validate(); err != nil {
		return err
	}
	var fingerprint, result string
	if err := tx.QueryRowContext(ctx, "SELECT fingerprint,result FROM project_operation_receipts WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=?", scope.Owner, scope.Kind, scope.Resource, scope.Request).Scan(&fingerprint, &result); err != nil {
		return err
	}
	if fingerprint != scope.Fingerprint {
		return conflict()
	}
	if isErased([]byte(result)) {
		return nil
	}
	if !isPending([]byte(result)) {
		return fault.New(409, "operation_already_completed", "操作已经完成，请读取原回执")
	}
	update, err := tx.ExecContext(ctx, "UPDATE project_operation_receipts SET result=? WHERE owner_user_id=? AND resource_kind=? AND resource_id=? AND request_id=? AND fingerprint=?", erased, scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint)
	return dbwrite.RequireOne(update, err, conflict())
}
