package catalog

import (
	"bytes"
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
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const legacyModelsPath = ".runtime/independent-services/targets/models/service.db"
const legacyIdentityPath = ".runtime/independent-services/targets/identity/service.db"

// LegacyFileEvidence must come from the approved freeze record, not a digest
// computed by the caller from whatever happens to exist at the selected path.
type LegacyFileEvidence struct {
	Path   string
	Bytes  int64
	SHA256 string
}
type LegacyReadRequest struct {
	SnapshotRoot               string
	Manifest, Models, Identity LegacyFileEvidence
	SourceRevision             string
	// TempDir must already exist; the reader creates and removes its own 0700
	// directory here. No permanent target or database is written.
	TempDir string
}
type legacyManifestFile struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}
type legacyManifest struct {
	Files    map[string]legacyManifestFile `json:"files"`
	Symlinks map[string]string             `json:"symlinks"`
}

func legacyReadError() error {
	return fmt.Errorf("冻结来源文件、摘要、注册表或归属核验失败；未生成目录快照")
}

type legacyHeldFile struct {
	file     *os.File
	info     os.FileInfo
	path     string
	database bool
}

func (h *legacyHeldFile) verify() error {
	now, err := h.file.Stat()
	if err != nil {
		return legacyReadError()
	}
	path, err := os.Lstat(h.path)
	if err != nil || !path.Mode().IsRegular() || !os.SameFile(h.info, path) || !os.SameFile(h.info, now) || now.Size() != h.info.Size() || now.Mode() != h.info.Mode() || !now.ModTime().Equal(h.info.ModTime()) {
		return legacyReadError()
	}
	// Ctime catches writes whose mtime was deliberately restored. This is a
	// comparison of native metadata change time; access time is irrelevant.
	if !legacyFileVersion(h.info, now) {
		return legacyReadError()
	}
	if h.database {
		return legacyNoJournal(h.path)
	}
	return nil
}
func legacyNoJournal(path string) error {
	for _, suffix := range []string{"-wal", "-journal"} {
		st, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
			return fmt.Errorf("来源存在事务日志；需要完整冻结 bundle，不能单独读取数据库")
		}
	}
	return nil
}
func legacyOpenHeld(e LegacyFileEvidence, database bool) (*legacyHeldFile, error) {
	if !legacyDigest(e.SHA256) || e.Bytes <= 0 {
		return nil, legacyReadError()
	}
	path, err := filepath.Abs(e.Path)
	if err != nil {
		return nil, legacyReadError()
	}
	// Refuse symlinks in every existing component. The held descriptor and
	// digest, not a second open by SQLite, bind the bytes subsequently queried.
	for p := path; ; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			return nil, legacyReadError()
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, legacyReadError()
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != e.Bytes {
		f.Close()
		return nil, legacyReadError()
	}
	h := &legacyHeldFile{f, st, path, database}
	if err = h.verify(); err != nil {
		f.Close()
		return nil, err
	}
	return h, nil
}

type legacyContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r legacyContextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func legacyCopyHeld(ctx context.Context, h *legacyHeldFile, e LegacyFileEvidence, path string) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return legacyReadError()
	}
	defer out.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, digest), io.LimitReader(legacyContextReader{ctx, h.file}, e.Bytes+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || n != e.Bytes || hex.EncodeToString(digest.Sum(nil)) != e.SHA256 {
		return legacyReadError()
	}
	if out.Sync() != nil {
		return legacyReadError()
	}
	return h.verify()
}

// ReadLegacySnapshot verifies only the manifest and the two declared databases.
// It does not attest the entire resource bundle, decrypt keys, or open a target.
// SQL sees only private copies of the bytes hashed through held descriptors.
func ReadLegacySnapshot(ctx context.Context, request LegacyReadRequest) (out SourceSnapshot, resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			out = SourceSnapshot{}
			resultErr = ctx.Err()
		}
	}()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if request.SourceRevision != LegacyModelsSourceRevision || request.Manifest.Bytes > 64<<20 || request.Models.Bytes > 2<<30 || request.Identity.Bytes > 256<<20 {
		return out, legacyReadError()
	}
	root, err := filepath.Abs(request.SnapshotRoot)
	if err != nil {
		return out, legacyReadError()
	}
	for _, item := range []struct {
		e        LegacyFileEvidence
		relative string
	}{{request.Models, legacyModelsPath}, {request.Identity, legacyIdentityPath}} {
		p, err := filepath.Abs(item.e.Path)
		if err != nil || p != filepath.Join(root, filepath.FromSlash(item.relative)) {
			return out, legacyReadError()
		}
	}
	dir, err := os.MkdirTemp(request.TempDir, "fpl-catalog-source-")
	if err != nil {
		return out, legacyReadError()
	}
	defer os.RemoveAll(dir)
	held := []*legacyHeldFile{}
	defer func() {
		for _, h := range held {
			h.file.Close()
		}
	}()
	paths := make([]string, 3)
	for i, e := range []LegacyFileEvidence{request.Manifest, request.Identity, request.Models} {
		h, err := legacyOpenHeld(e, i > 0)
		if err != nil {
			return out, err
		}
		held = append(held, h)
		paths[i] = filepath.Join(dir, fmt.Sprintf("source-%d", i))
		if err := legacyCopyHeld(ctx, h, e, paths[i]); err != nil {
			return out, err
		}
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil || !utf8.Valid(raw) {
		return out, legacyReadError()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if uniqueLegacyJSON(d, 0) != nil {
		return out, legacyReadError()
	}
	if _, err = d.Token(); err != io.EOF {
		return out, legacyReadError()
	}
	var manifest legacyManifest
	var manifestRaw struct {
		Files map[string]json.RawMessage `json:"files"`
	}
	if json.Unmarshal(raw, &manifestRaw) != nil {
		return out, legacyReadError()
	}
	if strictLegacyJSON(raw, &manifest, []string{"files", "symlinks"}) != nil {
		return out, legacyReadError()
	}
	for _, item := range []struct {
		e        LegacyFileEvidence
		relative string
	}{{request.Identity, legacyIdentityPath}, {request.Models, legacyModelsPath}} {
		var entry legacyManifestFile
		if strictLegacyJSON(manifestRaw.Files[item.relative], &entry, []string{"bytes", "sha256", "mode"}) != nil {
			return out, legacyReadError()
		}
		f, ok := manifest.Files[item.relative]
		if !ok || f.Bytes != item.e.Bytes || f.SHA256 != item.e.SHA256 || f.Mode > 0777 {
			return out, legacyReadError()
		}
		for _, suffix := range []string{"-wal", "-journal"} {
			if sidecar, ok := manifest.Files[item.relative+suffix]; ok && sidecar.Bytes != 0 {
				return out, legacyReadError()
			}
			if _, ok := manifest.Symlinks[item.relative+suffix]; ok {
				return out, legacyReadError()
			}
		}
		for link := range manifest.Symlinks {
			if link == item.relative || strings.HasPrefix(item.relative, link+"/") {
				return out, legacyReadError()
			}
		}
	}
	identity, err := legacyReadDB(ctx, paths[1])
	if err != nil {
		return out, err
	}
	defer identity.Close()
	models, err := legacyReadDB(ctx, paths[2])
	if err != nil {
		return out, err
	}
	defer models.Close()
	wire, err := legacyExtract(ctx, identity, models)
	if err != nil {
		return out, err
	}
	wire.Source = LegacySourceEvidence{request.Manifest.SHA256, request.Models.SHA256, request.Identity.SHA256, request.SourceRevision, "models", LegacyModelsSchemaVersion}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return out, legacyReadError()
	}
	out, err = DecodeLegacySnapshot(encoded)
	if err != nil {
		return SourceSnapshot{}, legacyReadError()
	}
	for _, h := range held {
		if err := h.verify(); err != nil {
			return SourceSnapshot{}, err
		}
	}
	if ctx.Err() != nil {
		return SourceSnapshot{}, ctx.Err()
	}
	out.readerVerified = true
	return out, nil
}
func legacyReadDB(ctx context.Context, path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	q.Set("immutable", "1")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "trusted_schema(0)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, legacyReadError()
	}
	db.SetMaxOpenConns(1)
	fail := func() (*sql.DB, error) { db.Close(); return nil, legacyReadError() }
	var integrity string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity) != nil || integrity != "ok" {
		return fail()
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fail()
	}
	bad := rows.Next()
	err = rows.Err()
	rows.Close()
	if bad || err != nil {
		return fail()
	}
	return db, nil
}
func legacyColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	var kind, ddl string
	if db.QueryRowContext(ctx, "SELECT type,sql FROM sqlite_master WHERE name=?", table).Scan(&kind, &ddl) != nil || kind != "table" || ddl != legacyReaderDDL[table] {
		return nil, legacyReadError()
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_xinfo("`+table+`")`)
	if err != nil {
		return nil, legacyReadError()
	}
	defer rows.Close()
	cols := []string{}
	for rows.Next() {
		var cid, notnull, pk, hidden int
		var name, typ string
		var def any
		if rows.Scan(&cid, &name, &typ, &notnull, &def, &pk, &hidden) != nil || hidden != 0 {
			return nil, legacyReadError()
		}
		cols = append(cols, name)
	}
	if rows.Err() != nil {
		return nil, legacyReadError()
	}
	return cols, nil
}
func legacyExtract(ctx context.Context, identity, models *sql.DB) (legacySnapshotWire, error) {
	w := legacySnapshotWire{FormatVersion: 1, Columns: map[string][]string{}, Accounts: []string{}, Ledger: []LegacyMigration{}}
	users, err := legacyColumns(ctx, identity, "users")
	if err != nil || !slices.Equal(users, []string{"id", "username", "username_normalized", "display_name", "email", "email_normalized", "avatar_relative_path", "avatar_content_type", "avatar_content_sha256", "password_hash", "status", "is_platform_admin", "platform_role", "must_change_password", "revision", "last_login_at", "created_at", "updated_at"}) {
		return w, legacyReadError()
	}
	rows, err := identity.QueryContext(ctx, "SELECT id FROM users ORDER BY id")
	if err != nil {
		return w, legacyReadError()
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			rows.Close()
			return w, legacyReadError()
		}
		if len(w.Accounts) >= 10000 {
			rows.Close()
			return w, legacyReadError()
		}
		w.Accounts = append(w.Accounts, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return w, legacyReadError()
	}
	cols, err := legacyColumns(ctx, models, "_fpl_service_schema")
	if err != nil || !slices.Equal(cols, []string{"position", "service", "version", "checksum"}) {
		return w, legacyReadError()
	}
	rows, err = models.QueryContext(ctx, "SELECT position,service,version,checksum FROM _fpl_service_schema ORDER BY position")
	if err != nil {
		return w, legacyReadError()
	}
	for rows.Next() {
		var m LegacyMigration
		if rows.Scan(&m.Position, &m.Service, &m.Version, &m.Checksum) != nil {
			rows.Close()
			return w, legacyReadError()
		}
		if len(w.Ledger) >= LegacyModelsSchemaVersion {
			rows.Close()
			return w, legacyReadError()
		}
		w.Ledger = append(w.Ledger, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || !slices.Equal(w.Ledger, LegacyModelsLedger()) {
		return w, legacyReadError()
	}
	for table, want := range LegacyModelsColumns() {
		cols, err := legacyColumns(ctx, models, table)
		if err != nil || !slices.Equal(cols, want) {
			return w, legacyReadError()
		}
		w.Columns[table] = cols
		data, err := legacyReadRows(ctx, models, table, cols)
		if err != nil {
			return w, err
		}
		switch table {
		case "model_suppliers":
			w.Suppliers = data
		case "model_providers":
			w.Providers = data
		case "model_entries":
			w.Entries = data
		case "model_catalog_state":
			w.States = data
		case "model_account_defaults":
			w.Defaults = data
		}
	}
	return w, nil
}
func legacyReadRows(ctx context.Context, db *sql.DB, table string, cols []string) ([]json.RawMessage, error) {
	expressions := make([]string, len(cols))
	for i, col := range cols {
		expressions[i] = `"` + col + `"`
		if col == "created_at" || col == "updated_at" || col == "enabled" {
			typ := "TEXT"
			if col == "enabled" {
				typ = "INTEGER"
				var invalid int
				if db.QueryRowContext(ctx, `SELECT count(*) FROM "`+table+`" WHERE typeof(enabled)!='integer' OR enabled NOT IN (0,1)`).Scan(&invalid) != nil || invalid != 0 {
					return nil, legacyReadError()
				}
			}
			expressions[i] = `CAST("` + col + `" AS ` + typ + `)`
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT `+strings.Join(expressions, ",")+` FROM "`+table+`" ORDER BY rowid`)
	if err != nil {
		return nil, legacyReadError()
	}
	defer rows.Close()
	out := []json.RawMessage{}
	total := 0
	for rows.Next() {
		values := make([]any, len(cols))
		targets := make([]any, len(cols))
		for i := range values {
			targets[i] = &values[i]
		}
		if rows.Scan(targets...) != nil {
			return nil, legacyReadError()
		}
		obj := map[string]any{}
		for i, col := range cols {
			value := values[i]
			if text, ok := value.(string); ok && !utf8.ValidString(text) {
				return nil, legacyReadError()
			}
			switch col {
			case "sort_order", "revision":
				if _, ok := value.(int64); !ok {
					return nil, legacyReadError()
				}
			case "model_ids", "capabilities", "categories":
				s, ok := value.(string)
				if !ok {
					return nil, legacyReadError()
				}
				raw := []byte(s)
				d := json.NewDecoder(bytes.NewReader(raw))
				d.UseNumber()
				if uniqueLegacyJSON(d, 0) != nil {
					return nil, legacyReadError()
				}
				if _, e := d.Token(); e != io.EOF {
					return nil, legacyReadError()
				}
				value = json.RawMessage(raw)
			case "enabled":
				switch v := value.(type) {
				case int64:
					if v != 0 && v != 1 {
						return nil, legacyReadError()
					}
					value = v == 1
				default:
					return nil, legacyReadError()
				}
			}
			obj[col] = value
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			return nil, legacyReadError()
		}
		total += len(raw)
		if total > 32<<20 {
			return nil, legacyReadError()
		}
		out = append(out, raw)
	}
	if rows.Err() != nil {
		return nil, legacyReadError()
	}
	return out, nil
}
