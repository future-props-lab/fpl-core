package operations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/internal/dbwrite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const SessionResultLimit = 100
const SessionTotalLimit = 1000
const SessionByteLimit = 64 << 20

const sessionTable = "fpl_session_operation_results"

type resultMarker struct {
	Schema int    `json:"schema_version"`
	State  string `json:"state"`
	SHA256 string `json:"result_sha256"`
}

func resultDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func sessionMarker(raw []byte) ([]byte, error) {
	return json.Marshal(map[string]resultMarker{"__fpl_go_receipt__": {2, "completed", resultDigest(raw)}})
}

// IsSessionResult identifies a completed receipt whose body is deliberately
// session-only. The marker never grants permission to execute the request again.
func IsSessionResult(raw []byte) bool {
	_, ok := parseSessionMarker(raw)
	return ok
}

func parseSessionMarker(raw []byte) (resultMarker, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
		return resultMarker{}, false
	}
	var marker resultMarker
	if json.Unmarshal(fields["__fpl_go_receipt__"], &marker) != nil || marker.Schema != 2 || marker.State != "completed" || !fingerprintPattern.MatchString(marker.SHA256) {
		return resultMarker{}, false
	}
	return marker, true
}

func expiredResult() error {
	return fault.New(410, "operation_result_expired", "此操作已经完成，本次会话的结果已清理；请重新读取当前项目，原操作不会重复执行")
}

// PrepareSession configures the provider's single owned SQLite connection.
// TEMP bodies remain in RAM, including their rollback journals. Closing the
// database or crashing the process discards them without any shutdown cleanup.
func PrepareSession(ctx context.Context, db *sql.DB) error {
	if db.Stats().MaxOpenConnections != 1 {
		return fmt.Errorf("session receipts require one provider-owned SQLite connection")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var mode int
	if err := conn.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&mode); err != nil {
		return err
	}
	if mode != 2 {
		if _, err := conn.ExecContext(ctx, "PRAGMA temp_store=MEMORY"); err != nil {
			return err
		}
	}
	return nil
}

func hasSessionTable(ctx context.Context, q Query) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_temp_master WHERE type='table' AND name=?)", sessionTable).Scan(&exists)
	return exists, err
}

// StoreSessionResult joins the business transaction. A rolled back business
// write rolls back both its durable completion marker and its in-memory body.
func StoreSessionResult(ctx context.Context, tx *sql.Tx, scope Scope, raw []byte) ([]byte, error) {
	if err := scope.validate(); err != nil {
		return nil, err
	}
	if IsSessionResult(raw) {
		return nil, fmt.Errorf("session marker cannot be supplied as an operation result")
	}
	stored, err := EncodeResult(raw)
	if err != nil {
		return nil, err
	}
	var mode int
	if err := tx.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&mode); err != nil || mode != 2 {
		return nil, fmt.Errorf("session result memory store is unavailable; no durable body was written")
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS fpl_session_operation_results (
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 owner TEXT NOT NULL,kind TEXT NOT NULL,resource TEXT NOT NULL,request TEXT NOT NULL,
 fingerprint TEXT NOT NULL,digest TEXT NOT NULL,body BLOB NOT NULL,
 UNIQUE(owner,kind,resource,request)
)`); err != nil {
		return nil, err
	}
	digest := resultDigest(raw)
	saved, err := tx.ExecContext(ctx, `INSERT INTO temp.fpl_session_operation_results(owner,kind,resource,request,fingerprint,digest,body) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(owner,kind,resource,request) DO UPDATE SET fingerprint=excluded.fingerprint,digest=excluded.digest,body=excluded.body`, scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint, digest, stored)
	if err := dbwrite.RequireOne(saved, err, fault.New(503, "operation_result_unconfirmed", "未能保存本次操作回执")); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.fpl_session_operation_results WHERE seq IN
 (SELECT seq FROM temp.fpl_session_operation_results WHERE owner=? AND resource=? ORDER BY seq DESC LIMIT -1 OFFSET ?)`, scope.Owner, scope.Resource, SessionResultLimit); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.fpl_session_operation_results WHERE seq IN
 (SELECT seq FROM temp.fpl_session_operation_results ORDER BY seq DESC LIMIT -1 OFFSET ?)`, SessionTotalLimit); err != nil {
		return nil, err
	}
	if err := trimSessionBytes(ctx, tx, SessionByteLimit); err != nil {
		return nil, err
	}
	// Eviction may legitimately remove no rows. Verify both bounds before
	// publishing a completion marker, even if a trigger skipped a deletion.
	if err := requireCleared(ctx, tx, `SELECT
 EXISTS(SELECT 1 FROM temp.fpl_session_operation_results WHERE owner=? AND resource=? LIMIT 1 OFFSET ?)
 OR EXISTS(SELECT 1 FROM temp.fpl_session_operation_results LIMIT 1 OFFSET ?)`,
		scope.Owner, scope.Resource, SessionResultLimit, SessionTotalLimit); err != nil {
		return nil, err
	}
	return sessionMarker(raw)
}

func trimSessionBytes(ctx context.Context, tx *sql.Tx, limit int64) error {
	for {
		var size int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(length(body)),0) FROM temp.fpl_session_operation_results").Scan(&size); err != nil {
			return err
		}
		if size <= limit {
			return nil
		}
		evicted, err := tx.ExecContext(ctx, "DELETE FROM temp.fpl_session_operation_results WHERE seq=(SELECT min(seq) FROM temp.fpl_session_operation_results)")
		if err := dbwrite.RequireOne(evicted, err, fmt.Errorf("session result eviction made no progress")); err != nil {
			return err
		}
	}
}

// ResolveResult checks the durable row first at the call site; a TEMP entry by
// itself is never evidence of a committed operation or another owner's result.
func ResolveResult(ctx context.Context, q Query, scope Scope, raw []byte) ([]byte, error) {
	decoded, err := DecodeResult(raw)
	if err != nil {
		return nil, err
	}
	marker, ok := parseSessionMarker(decoded)
	if !ok {
		return decoded, nil
	}
	exists, err := hasSessionTable(ctx, q)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, expiredResult()
	}
	var fingerprint, digest string
	var body []byte
	err = q.QueryRowContext(ctx, `SELECT fingerprint,digest,body FROM temp.fpl_session_operation_results WHERE owner=? AND kind=? AND resource=? AND request=?`, scope.Owner, scope.Kind, scope.Resource, scope.Request).Scan(&fingerprint, &digest, &body)
	if err == sql.ErrNoRows {
		return nil, expiredResult()
	}
	if err != nil {
		return nil, err
	}
	if fingerprint != scope.Fingerprint || digest != marker.SHA256 {
		return nil, fmt.Errorf("session result identity does not match its committed receipt")
	}
	result, err := DecodeResult(body)
	if err != nil || resultDigest(result) != marker.SHA256 {
		return nil, fmt.Errorf("session result integrity failure")
	}
	return result, nil
}

// ClearSessionOwner drops only this account's temporary bodies when its last
// editor window closes. Durable request identities and other accounts survive.
func ClearSessionOwner(ctx context.Context, db *sql.DB, owner string) error {
	return sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		exists, err := hasSessionTable(ctx, tx)
		if err != nil || !exists {
			return err
		}
		if err := deleteSessionResults(ctx, tx, "owner=?", owner); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM temp.fpl_session_operation_results").Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			_, err = tx.ExecContext(ctx, "DROP TABLE temp.fpl_session_operation_results")
		}
		return err
	})
}

func clearSessionResource(ctx context.Context, tx *sql.Tx, owner, kind, resource, exceptRequest string) error {
	exists, err := hasSessionTable(ctx, tx)
	if err != nil || !exists {
		return err
	}
	where := "owner=? AND kind=? AND resource=?"
	args := []any{owner, kind, resource}
	if exceptRequest != "" {
		where += " AND request!=?"
		args = append(args, exceptRequest)
	}
	return deleteSessionResults(ctx, tx, where, args...)
}

func deleteSessionResults(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM temp.fpl_session_operation_results WHERE "+where, args...); err != nil {
		return err
	}
	return requireCleared(ctx, tx, "SELECT EXISTS(SELECT 1 FROM temp.fpl_session_operation_results WHERE "+where+")", args...)
}

// RetireLegacyResults is explicit provider-owned maintenance, never an implicit
// startup migration. It preserves reservations and unfinished custom workflows.
// No task, event, current document or material record is inspected or deleted.
func RetireLegacyResults(ctx context.Context, db *sql.DB) (int, error) {
	count := 0
	err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT rowid FROM project_operation_receipts ORDER BY rowid")
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			var raw []byte
			if err := tx.QueryRowContext(ctx, "SELECT result FROM project_operation_receipts WHERE rowid=?", id).Scan(&raw); err != nil {
				return err
			}
			decoded, err := DecodeResult(raw)
			if err != nil {
				return err
			}
			if bytes.Equal(bytes.TrimSpace(decoded), []byte("null")) {
				return fmt.Errorf("invalid historical result; no rows retired")
			}
			if isPending(decoded) || isErased(decoded) || IsSessionResult(decoded) {
				continue
			}
			var state struct {
				State string `json:"state"`
			}
			if json.Unmarshal(decoded, &state) != nil || (state.State != "" && state.State != "completed") {
				continue
			}
			marker, err := sessionMarker(decoded)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE project_operation_receipts SET result=? WHERE rowid=?", string(marker), id); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
