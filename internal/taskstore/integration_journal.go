package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

// Reserved account-private config rows reuse the original Core schema. No
// public config-key RPC exposes this namespace, and ordinary Open creates none.
type integrationAttempt struct {
	Schema  int             `json:"schema_version"`
	Nonce   string          `json:"nonce"`
	Binding string          `json:"binding"`
	Phase   string          `json:"phase"`
	Issued  bool            `json:"issued"`
	Report  json.RawMessage `json:"report,omitempty"`
}

// Redaction can expand a valid 1 MiB remote result; match the shared outcome
// journal's bound instead of truncating evidence after a tool has already run.
const maxIntegrationReport = 32 << 20

func integrationAttemptKey(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", fault.New(422, "invalid_integration_task", "集成任务编号无效")
	}
	return ".go-integration-attempt-v1:" + id, nil
}

type attemptReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readIntegrationAttempt(ctx context.Context, db attemptReader, id string) (out integrationAttempt, revision int64, err error) {
	key, err := integrationAttemptKey(id)
	if err != nil {
		return out, 0, err
	}
	var raw string
	err = db.QueryRowContext(ctx, "SELECT revision,value FROM configs WHERE id=?", key).Scan(&revision, &raw)
	if err == sql.ErrNoRows {
		return out, 0, fault.New(409, "integration_not_owned", "任务没有本服务的执行领取事实")
	}
	if err != nil {
		return
	}
	bad := func() (integrationAttempt, int64, error) {
		return out, revision, fault.New(409, "integration_journal_unrecognized", "集成领取事实不可识别；未接管或重写")
	}
	if len(raw) > maxIntegrationReport || revision < 0 {
		return bad()
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || out.Schema != 1 || out.Nonce == "" || len(out.Binding) != 64 {
		return bad()
	}
	nonce, parseErr := uuid.Parse(out.Nonce)
	decoded, hexErr := hex.DecodeString(out.Binding)
	if parseErr != nil || nonce.String() != out.Nonce || hexErr != nil || len(decoded) != 32 {
		return bad()
	}
	switch out.Phase {
	case "prepared", "unissued":
		if out.Issued || len(out.Report) != 0 {
			return bad()
		}
	case "issued":
		if !out.Issued || len(out.Report) != 0 {
			return bad()
		}
	case "observed":
		if !json.Valid(out.Report) {
			return bad()
		}
	case "settled":
		if len(out.Report) != 0 {
			return bad()
		}
	default:
		return bad()
	}
	return
}
func (a *OwnedIntegration) proof(ctx context.Context, db attemptReader) (integrationAttempt, int64, error) {
	journal, revision, err := readIntegrationAttempt(ctx, db, a.ID())
	if err != nil {
		return journal, revision, err
	}
	if journal.Nonce != a.nonce || journal.Binding != a.binding {
		return journal, revision, fault.New(409, "integration_not_owned", "集成领取事实与当前句柄不匹配")
	}
	return journal, revision, nil
}
func writeIntegrationAttempt(ctx context.Context, tx *sql.Tx, id string, journal integrationAttempt, revision int64) error {
	if revision == int64(^uint64(0)>>1) {
		return fault.New(503, "integration_journal_unavailable", "集成账本修订已耗尽")
	}
	key, err := integrationAttemptKey(id)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if len(raw) > maxIntegrationReport {
		return fault.New(422, "integration_report_too_large", "集成回执超过限制")
	}
	result, err := tx.ExecContext(ctx, "UPDATE configs SET revision=revision+1,value=? WHERE id=? AND revision=?", string(raw), key, revision)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(409, "revision_conflict", "集成账本已更新")
	}
	return nil
}
