package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// These are the provider's complete frozen Identity tables, including audit
// intents, encrypted credentials and cloud-control facts omitted by portable
// business backups. Unknown state is copied, never treated as queued work.
var sourceIdentityTables = []string{
	"users", "auth_sessions", "cloud_control_factors", "cloud_control_unlocks",
	"identity_account_events", "identity_certification_audit_receipts", "identity_import_receipts",
	"identity_integration_intents", "identity_model_audit_intents", "identity_model_audit_receipts",
	"identity_visual_generation_approvals", "management_api_keys", "registration_invite_codes",
	"registration_redemptions", "security_audit_events",
}

type SourceImportReceipt struct {
	Schema    int              `json:"schema_version"`
	SourceSHA string           `json:"source_sha256"`
	Tables    map[string]int64 `json:"tables"`
}
type identitySnapshot struct {
	db           *sql.DB
	file         *os.File
	info         os.FileInfo
	path, digest string
}

func (s *identitySnapshot) Close() { s.db.Close(); s.file.Close() }
func (s *identitySnapshot) verify() error {
	current, err := os.Lstat(s.path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(current, s.info) || current.Size() != s.info.Size() || current.Mode().Perm()&0222 != 0 {
		return fmt.Errorf("冻结身份快照在迁入期间已变化")
	}
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, s.file); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != s.digest {
		return fmt.Errorf("冻结身份快照摘要不符")
	}
	return nil
}
func openIdentitySnapshot(ctx context.Context, path, digest string) (_ *identitySnapshot, resultErr error) {
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != 32 || strings.ToLower(digest) != digest {
		return nil, fmt.Errorf("必须提供冻结身份快照的完整 SHA-256")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0277 != 0 {
		return nil, fmt.Errorf("身份来源必须是仅当前用户可读的冻结普通文件")
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if sidecar, err := os.Lstat(path + suffix); err == nil {
			if !sidecar.Mode().IsRegular() || sidecar.Size() != 0 {
				return nil, fmt.Errorf("冻结身份快照仍含未合并的事务日志")
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			file.Close()
		}
	}()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, fmt.Errorf("冻结身份快照在打开前已变化")
	}
	u := url.URL{Scheme: "file", Path: path}
	query := u.Query()
	query.Set("mode", "ro")
	query.Set("immutable", "1")
	query.Add("_pragma", "query_only(1)")
	query.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer func() {
		if resultErr != nil {
			db.Close()
		}
	}()
	snapshot := &identitySnapshot{db: db, file: file, info: actual, path: path, digest: digest}
	if err := snapshot.verify(); err != nil {
		return nil, err
	}
	if err := sqlite.Check(ctx, db, "identity", SourceMigrations()); err != nil {
		return nil, err
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return nil, fmt.Errorf("冻结身份快照完整性检查未通过")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	invalid := rows.Next()
	rowErr := rows.Err()
	rows.Close()
	if invalid || rowErr != nil {
		return nil, fmt.Errorf("冻结身份快照存在失效关联")
	}
	rows, err = db.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema'")
	if err != nil {
		return nil, err
	}
	count := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		if !slices.Contains(sourceIdentityTables, name) {
			rows.Close()
			return nil, fmt.Errorf("冻结身份快照含未登记的业务表")
		}
		count++
	}
	rowErr = rows.Err()
	rows.Close()
	if rowErr != nil || count != len(sourceIdentityTables) {
		return nil, fmt.Errorf("冻结身份快照业务表不完整")
	}
	return snapshot, nil
}

func identityTableColumns(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, table string, skipGoColumns bool) ([]string, error) {
	if !slices.Contains(sourceIdentityTables, table) {
		return nil, fmt.Errorf("未登记的身份数据表")
	}
	rows, err := q.QueryContext(ctx, "PRAGMA table_info(\""+table+"\")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var position, notNull, primary int
		var name, kind string
		var defaults any
		if err := rows.Scan(&position, &name, &kind, &notNull, &defaults, &primary); err != nil {
			return nil, err
		}
		if name != "go_local_owner" || !skipGoColumns {
			result = append(result, name)
		}
	}
	return result, rows.Err()
}

func emptyIdentityDestination(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	var users, bootstrap int
	if err := q.QueryRowContext(ctx, "SELECT count(*),COALESCE(sum(go_local_owner),0) FROM users").Scan(&users, &bootstrap); err != nil {
		return err
	}
	if users != 1 || bootstrap != 1 {
		return fmt.Errorf("身份目标不是新建空实例；禁止合并或覆盖账号")
	}
	for _, table := range append(slices.Clone(sourceIdentityTables), "account_session", "account_application", "identity_bridge_binding", "app_login", "app_client", "login_attempt", "identity_go_bridges", "identity_go_setup_requests", "identity_go_setup_app_secrets") {
		if table == "users" {
			continue
		}
		var count int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM \""+table+"\"").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("身份目标已有业务状态，不能覆盖")
		}
	}
	return nil
}

// ImportSourceSnapshot requires an explicit migration under the provider's
// lifetime lock and a freshly provisioned destination. It copies every frozen
// table without merging accounts, activating sessions or replaying intents.
// prepare provisions destination-owned profile storage before the DB commit.
func (s *Store) ImportSourceSnapshot(ctx context.Context, path, digest string, prepare func(context.Context, Account) error) (receipt SourceImportReceipt, resultErr error) {
	source, err := openIdentitySnapshot(ctx, path, digest)
	if err != nil {
		return receipt, err
	}
	defer source.Close()
	var saved string
	err = s.db.QueryRowContext(ctx, "SELECT receipt FROM identity_go_snapshot_imports WHERE source_sha256=?", digest).Scan(&saved)
	if err == nil {
		if json.Unmarshal([]byte(saved), &receipt) != nil || receipt.SourceSHA != digest || receipt.Schema != 1 {
			return receipt, fmt.Errorf("身份迁入回执不可读")
		}
		return receipt, nil
	}
	if err != sql.ErrNoRows {
		return receipt, err
	}
	for _, table := range sourceIdentityTables {
		from, err := identityTableColumns(ctx, source.db, table, false)
		if err != nil {
			return receipt, err
		}
		into, err := identityTableColumns(ctx, s.db, table, true)
		if err != nil {
			return receipt, err
		}
		if !slices.Equal(from, into) {
			return receipt, fmt.Errorf("身份来源字段与提供方模式不一致")
		}
	}
	if err := emptyIdentityDestination(ctx, s.db); err != nil {
		return receipt, err
	}
	// Refuse incompatible identity indexes instead of silently merging or
	// granting an administrator role based on one inconsistent legacy flag.
	var invalid int
	if err := source.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE username_normalized!=lower(username) OR status NOT IN ('active','disabled') OR platform_role NOT IN ('admin','user') OR is_platform_admin!=(platform_role='admin') OR revision<0`).Scan(&invalid); err != nil || invalid != 0 {
		return receipt, fmt.Errorf("身份来源的账号索引或角色不一致")
	}
	rows, err := source.db.QueryContext(ctx, "SELECT "+strings.Replace(publicColumns, "go_local_owner", "0", 1)+" FROM users ORDER BY id")
	if err != nil {
		return receipt, err
	}
	accounts := []Account{}
	for rows.Next() {
		profile, err := account(rows)
		if err != nil {
			rows.Close()
			return receipt, err
		}
		accounts = append(accounts, profile)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return receipt, err
	}
	if len(accounts) == 0 {
		return receipt, fmt.Errorf("冻结身份来源没有账号，不能以空库替代")
	}
	if prepare != nil {
		for _, profile := range accounts {
			if err := prepare(ctx, profile); err != nil {
				return receipt, err
			}
		}
	}
	receipt = SourceImportReceipt{Schema: 1, SourceSHA: digest, Tables: map[string]int64{}}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := emptyIdentityDestination(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM users WHERE go_local_owner=1"); err != nil {
			return err
		}
		for _, table := range sourceIdentityTables {
			columns, err := identityTableColumns(ctx, source.db, table, false)
			if err != nil {
				return err
			}
			quoted := make([]string, len(columns))
			selected := make([]string, len(columns))
			for i, column := range columns {
				quoted[i] = "\"" + strings.ReplaceAll(column, "\"", "\"\"") + "\""
				// Expressions have no declared DATETIME affinity in the driver.
				// Preserve original SQLite text, blobs and numbers verbatim.
				selected[i] = "CASE WHEN 1 THEN " + quoted[i] + " END"
			}
			rows, err := source.db.QueryContext(ctx, "SELECT "+strings.Join(selected, ",")+" FROM \""+table+"\"")
			if err != nil {
				return err
			}
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",")
			statement, err := tx.PrepareContext(ctx, "INSERT INTO \""+table+"\"("+strings.Join(quoted, ",")+") VALUES("+placeholders+")")
			if err != nil {
				rows.Close()
				return err
			}
			count := int64(0)
			for rows.Next() {
				values := make([]any, len(columns))
				pointers := make([]any, len(columns))
				for i := range values {
					pointers[i] = &values[i]
				}
				if err := rows.Scan(pointers...); err != nil {
					rows.Close()
					statement.Close()
					return err
				}
				if _, err := statement.ExecContext(ctx, values...); err != nil {
					rows.Close()
					statement.Close()
					return fmt.Errorf("身份数据写入失败；没有提交半份迁入")
				}
				count++
			}
			err = rows.Err()
			rows.Close()
			statement.Close()
			if err != nil {
				return err
			}
			receipt.Tables[table] = count
		}
		violations, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
		if err != nil {
			return err
		}
		invalid := violations.Next()
		rowErr := violations.Err()
		violations.Close()
		if invalid || rowErr != nil {
			return fmt.Errorf("身份迁入后的关联检查未通过")
		}
		if err := source.verify(); err != nil {
			return err
		}
		raw, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO identity_go_snapshot_imports(source_sha256,receipt,created_at) VALUES(?,?,?)", digest, string(raw), s.now().UTC().Format("2006-01-02 15:04:05.000000"))
		return err
	})
	return receipt, err
}
