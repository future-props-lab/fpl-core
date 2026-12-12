package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// WorkspaceAccountSnapshot is a provider-owned component snapshot, not an
// account grant or a whole-source migration receipt. Password hashes and private
// profile columns cannot be logged or passed through ordinary JSON responses.
type WorkspaceAccountSnapshot struct {
	workspaceAccountSnapshotPrivacy
	mu          sync.Mutex
	source      *Store
	account     Account
	cells       []workspaceCell
	hash        [32]byte
	closeSource func() error
}
type workspaceCell struct{ Kind, Value string }

// SHA256 identifies the exact captured account cells without exposing them.
// It is handover evidence, never an account grant or password proof.
func (s *WorkspaceAccountSnapshot) SHA256() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return hex.EncodeToString(s.hash[:])
}

var workspaceUserColumns = []string{"id", "username", "username_normalized", "display_name", "email", "email_normalized", "avatar_relative_path", "avatar_content_type", "avatar_content_sha256", "password_hash", "status", "is_platform_admin", "platform_role", "must_change_password", "revision", "last_login_at", "created_at", "updated_at", "go_local_owner"}

// Promote redaction to both values and pointers without copying live state.
type workspaceAccountSnapshotPrivacy struct{}

func (workspaceAccountSnapshotPrivacy) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private original workspace account]")
}
func (workspaceAccountSnapshotPrivacy) MarshalJSON() ([]byte, error) {
	return nil, workspaceAccountConflict()
}
func workspaceAccountConflict() error {
	return fmt.Errorf("原工作空间账号快照缺失、已变化或不属于本次交接")
}

func workspaceUserCells(ctx context.Context, q queryAccount, id string) ([]workspaceCell, error) {
	projection := []string{}
	for _, name := range workspaceUserColumns {
		projection = append(projection, "typeof("+name+")", "CASE WHEN typeof("+name+") IN ('text','blob') THEN hex(CAST("+name+" AS BLOB)) ELSE "+name+" END")
	}
	values := make([]any, len(projection))
	targets := make([]any, len(projection))
	for i := range targets {
		targets[i] = &values[i]
	}
	if err := q.QueryRowContext(ctx, "SELECT "+strings.Join(projection, ",")+" FROM users WHERE id=?", id).Scan(targets...); err != nil {
		return nil, err
	}
	result := make([]workspaceCell, len(workspaceUserColumns))
	for i := range result {
		kind, ok := values[2*i].(string)
		if !ok {
			return nil, workspaceAccountConflict()
		}
		value := values[2*i+1]
		cell := workspaceCell{Kind: kind}
		switch kind {
		case "null":
			if value != nil {
				return nil, workspaceAccountConflict()
			}
		case "integer":
			n, ok := value.(int64)
			if !ok {
				return nil, workspaceAccountConflict()
			}
			cell.Value = strconv.FormatInt(n, 10)
		case "real":
			n, ok := value.(float64)
			if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, workspaceAccountConflict()
			}
			cell.Value = strconv.FormatUint(math.Float64bits(n), 16)
		case "text", "blob":
			text, ok := value.(string)
			if !ok || len(text) > 8<<20 {
				return nil, workspaceAccountConflict()
			}
			if _, err := hex.DecodeString(text); err != nil {
				return nil, workspaceAccountConflict()
			}
			cell.Value = text
		default:
			return nil, workspaceAccountConflict()
		}
		result[i] = cell
	}
	return result, nil
}

type queryAccount interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func workspaceCellsHash(cells []workspaceCell) [32]byte {
	raw, _ := json.Marshal(cells)
	return sha256.Sum256(raw)
}

// SnapshotWorkspaceAccount selects exactly one existing, non-bootstrap account.
// The owning export coordinator must independently authorize its application
// scope and published source proof before lending this snapshot to an importer.
func (s *Store) SnapshotWorkspaceAccount(ctx context.Context, id string) (*WorkspaceAccountSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	a, err := account(tx.QueryRowContext(ctx, "SELECT "+publicColumns+" FROM users WHERE id=? AND status='active'", id))
	if err != nil {
		return nil, err
	}
	if a.Legacy || a.MustChangePassword {
		return nil, workspaceAccountConflict()
	}
	cells, err := workspaceUserCells(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return &WorkspaceAccountSnapshot{source: s, account: a, cells: cells, hash: workspaceCellsHash(cells)}, nil
}
func (s *WorkspaceAccountSnapshot) Check(ctx context.Context) error {
	if s == nil {
		return workspaceAccountConflict()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check(ctx)
}
func (s *WorkspaceAccountSnapshot) check(ctx context.Context) error {
	if s.source == nil || len(s.cells) != len(workspaceUserColumns) {
		return workspaceAccountConflict()
	}
	cells, err := workspaceUserCells(ctx, s.source.db, s.account.ID)
	if err != nil || workspaceCellsHash(cells) != s.hash {
		return workspaceAccountConflict()
	}
	return ctx.Err()
}
func (s *WorkspaceAccountSnapshot) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closeSource != nil {
		_ = s.closeSource()
		s.closeSource = nil
	}
	s.source = nil
	s.cells = nil
	s.account = Account{}
	s.hash = [32]byte{}
}

// ReadWorkspaceAccount is explicit provider-owned export from an existing
// native identity store. It acquires no writer/service lock and opens no empty
// replacement. The source application's publication is checked by its caller.
func ReadWorkspaceAccount(ctx context.Context, root, id string) (*WorkspaceAccountSnapshot, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity.db"), true)
	if err != nil {
		return nil, err
	}
	if err = sqlite.Check(ctx, db, "core-identity", Migrations()); err != nil {
		db.Close()
		return nil, err
	}
	s := newStore(db)
	snapshot, err := s.SnapshotWorkspaceAccount(ctx, id)
	if err != nil {
		db.Close()
		return nil, err
	}
	snapshot.closeSource = db.Close
	return snapshot, nil
}

// InitializeFromWorkspaceAccount creates only a new component database. It
// preserves the original ID, password hash, profile, roles, revisions and SQL
// timestamp bytes. Sessions, other accounts and application grants are not
// copied or invented; the owning coordinator provisions a separate installation.
func InitializeFromWorkspaceAccount(ctx context.Context, root string, snapshot *WorkspaceAccountSnapshot) (out *Store, resultErr error) {
	if snapshot == nil {
		return nil, workspaceAccountConflict()
	}
	snapshot.mu.Lock()
	defer snapshot.mu.Unlock()
	if err := snapshot.check(ctx); err != nil {
		return nil, err
	}
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "identity.db"))
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = fmt.Errorf("原账号交接未发布: %w", resultErr)
			db.Close()
		}
	}()
	if err = sqlite.Apply(ctx, db, "core-identity", Migrations()); err != nil {
		return nil, err
	}
	values := make([]any, len(snapshot.cells))
	marks := make([]string, len(values))
	for i, cell := range snapshot.cells {
		marks[i] = "?"
		switch cell.Kind {
		case "null":
			values[i] = nil
		case "integer":
			values[i], err = strconv.ParseInt(cell.Value, 10, 64)
		case "real":
			var bits uint64
			bits, err = strconv.ParseUint(cell.Value, 16, 64)
			values[i] = math.Float64frombits(bits)
		case "text", "blob":
			var raw []byte
			raw, err = hex.DecodeString(cell.Value)
			values[i] = raw
			if cell.Kind == "text" {
				values[i] = string(raw)
			}
		default:
			err = workspaceAccountConflict()
		}
		if err != nil {
			return nil, err
		}
	}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		changed, err := tx.ExecContext(ctx, "INSERT INTO users("+strings.Join(workspaceUserColumns, ",")+") VALUES("+strings.Join(marks, ",")+")", values...)
		if err != nil {
			return err
		}
		n, err := changed.RowsAffected()
		if err != nil || n != 1 {
			return workspaceAccountConflict()
		}
		read, err := workspaceUserCells(ctx, tx, snapshot.account.ID)
		if err != nil || workspaceCellsHash(read) != snapshot.hash {
			return workspaceAccountConflict()
		}
		return snapshot.check(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err = snapshot.check(ctx); err != nil {
		return nil, err
	}
	return newStore(db), nil
}
