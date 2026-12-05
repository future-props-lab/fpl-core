package sourceimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

// ReadAssetsSnapshot binds SQL to private copies of the approved manifest,
// Identity and Assets DB bytes. It never opens any asset original or source key.
func ReadAssetsSnapshot(ctx context.Context, r AssetsReadRequest) (out AssetsSnapshot, resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			if out.state != nil {
				out.Close()
			}
			out = AssetsSnapshot{}
			resultErr = ctx.Err()
		}
	}()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if r.SourceRevision != AssetsSourceRevision {
		return out, assetsInvalid()
	}
	root, e := filepath.Abs(r.SnapshotRoot)
	if e != nil {
		return out, assetsInvalid()
	}
	for _, p := range []struct {
		e   AssetsFileEvidence
		rel string
	}{{r.Identity, assetsIdentityRelative}, {r.Assets, assetsDBRelative}} {
		abs, e := filepath.Abs(p.e.Path)
		if e != nil || abs != filepath.Join(root, filepath.FromSlash(p.rel)) {
			return out, assetsInvalid()
		}
	}
	held := []*credentialsHeld{}
	defer func() {
		for _, h := range held {
			h.file.Close()
		}
	}()
	manifest, e := credentialsOpen(r.Manifest, assetsMaxManifestBytes)
	if e != nil {
		return out, assetsInvalid()
	}
	held = append(held, manifest)
	raw, e := manifest.read(ctx, r.Manifest)
	if e != nil {
		return out, assetsInvalid()
	}
	files, links, e := assetsReadManifest(raw)
	clear(raw)
	if e != nil {
		return out, e
	}
	for _, p := range []struct {
		e   AssetsFileEvidence
		rel string
	}{{r.Identity, assetsIdentityRelative}, {r.Assets, assetsDBRelative}} {
		f, ok := files[p.rel]
		if !ok || f.Bytes != p.e.Bytes || f.SHA256 != p.e.SHA256 || assetsPathLinked(p.rel, links) {
			return out, assetsInvalid()
		}
		for _, suffix := range []string{"-wal", "-journal"} {
			if f, ok := files[p.rel+suffix]; ok && f.Bytes != 0 {
				return out, assetsInvalid()
			}
			if assetsPathLinked(p.rel+suffix, links) {
				return out, assetsInvalid()
			}
		}
	}
	if _, e := privatefile.CheckRoot(r.TempDir); e != nil {
		return out, assetsInvalid()
	}
	dir, e := os.MkdirTemp(r.TempDir, "fpl-assets-metadata-")
	if e != nil {
		return out, assetsInvalid()
	}
	retained := false
	var disk *assetsDiskStore
	dbs := []*sql.DB{}
	copyEvidence := []AssetsFileEvidence{}
	copies := []*credentialsHeld{}
	dirInfo, e := os.Lstat(dir)
	if e != nil {
		return out, assetsInvalid()
	}
	defer func() {
		if retained {
			return
		}
		if disk == nil {
			// Bind only our creation descriptors, never reopen arbitrary replacement
			// files and assume ownership during failure cleanup.
			disk, _ = assetsRetainDisk(dir, dbs, copyEvidence, copies)
		}
		if disk != nil {
			if disk.close() != nil {
				resultErr = assetsInvalid()
			}
			return
		}
		for _, db := range dbs {
			db.Close()
		}
		for _, h := range copies {
			h.file.Close()
		}
		now, err := os.Lstat(dir)
		if err != nil || !os.SameFile(dirInfo, now) || os.Remove(dir) != nil {
			resultErr = assetsInvalid()
		}
	}()
	if os.Chmod(dir, 0700) != nil {
		return out, assetsInvalid()
	}
	for i, p := range []AssetsFileEvidence{r.Identity, r.Assets} {
		if assetsNoJournal(p.Path) != nil {
			return out, assetsInvalid()
		}
		h, e := credentialsOpen(p, assetsMaxDatabaseBytes)
		if e != nil {
			return out, assetsInvalid()
		}
		held = append(held, h)
		copyPath := filepath.Join(dir, fmt.Sprintf("bound-%d.db", i))
		copyHeld, proof, err := assetsCopyDB(ctx, h, p, copyPath)
		if copyHeld != nil {
			copies = append(copies, copyHeld)
			copyEvidence = append(copyEvidence, proof)
		}
		if err != nil {
			return out, assetsInvalid()
		}
		db, e := assetsReadDB(ctx, copyPath)
		if e != nil {
			return out, e
		}
		dbs = append(dbs, db)
	}
	disk, e = assetsRetainDisk(dir, dbs, copyEvidence, copies)
	if e != nil {
		return out, e
	}
	state := &assetsSnapshotState{source: AssetsSourceFingerprint{r.SourceRevision, r.Manifest.SHA256, r.Identity.SHA256, r.Assets.SHA256}, accounts: map[string]bool{}, tables: map[string]assetsTable{}, files: files, symlinks: links}
	var ddl string
	if dbs[0].QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='users'").Scan(&ddl) != nil || ddl != assetsIdentityDDL {
		return out, assetsInvalid()
	}
	rows, e := dbs[0].QueryContext(ctx, "SELECT CASE WHEN length(id) BETWEEN 1 AND 128 THEN id ELSE NULL END FROM users ORDER BY id")
	if e != nil {
		return out, assetsInvalid()
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil || !assetsSegment(id) || state.accounts[id] || len(state.accounts) >= 10000 {
			rows.Close()
			return out, assetsInvalid()
		}
		state.accounts[id] = true
		state.indexBytes += 256 + len(id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil || len(state.accounts) == 0 {
		return out, assetsInvalid()
	}
	rows, e = dbs[1].QueryContext(ctx, "SELECT CASE WHEN length(name)<=256 THEN name ELSE NULL END,CASE WHEN length(sql)<=1048576 THEN sql ELSE NULL END FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if e != nil {
		return out, assetsInvalid()
	}
	for rows.Next() {
		var name, ddl string
		if rows.Scan(&name, &ddl) != nil || len(state.tables) >= 256 || len(ddl) > 1<<20 {
			rows.Close()
			return out, assetsInvalid()
		}
		_, known := assetsDDL[name]
		if known && ddl != assetsDDL[name] {
			rows.Close()
			return out, assetsInvalid()
		}
		state.tables[name] = assetsTable{DDL: ddl, Known: known}
		state.indexBytes += 256 + len(name) + len(ddl)
		if state.indexBytes > assetsMaxTotalCellBytes {
			rows.Close()
			return out, assetsInvalid()
		}
		if !known {
			state.unknownTables++
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, assetsInvalid()
	}
	for table := range assetsDDL {
		if _, ok := state.tables[table]; !ok {
			return out, assetsInvalid()
		}
	}
	// Conservatively budget retained manifest and routing indexes separately
	// from streamed source values. Full history cells never enter this index.
	for p, f := range files {
		state.indexBytes += 512 + len(p) + len(f.SHA256)
	}
	for p, target := range links {
		state.indexBytes += 256 + len(p) + len(target)
	}
	if state.indexBytes > assetsMaxTotalCellBytes {
		return out, assetsInvalid()
	}
	total, cells := 0, 0
	for name, table := range state.tables {
		columns, e := assetsReadColumns(ctx, dbs[1], name)
		if e != nil || table.Known && !slices.Equal(columns, assetsColumns[name]) {
			return out, assetsInvalid()
		}
		table.Columns = columns
		for _, column := range columns {
			state.indexBytes += 64 + len(column)
		}
		if state.indexBytes > assetsMaxTotalCellBytes {
			return out, assetsInvalid()
		}
		e = assetsScanFacts(ctx, dbs[1], name, columns, &state.rows, &total, &cells, func(f assetsFact) error {
			ref, err := assetsCompactFact(f, table.Known, &state.indexBytes)
			if err != nil {
				return err
			}
			table.Rows = append(table.Rows, ref)
			return nil
		})
		if e != nil {
			return out, e
		}
		slices.SortStableFunc(table.Rows, func(a, b assetsFact) int { return strings.Compare(a.SHA256, b.SHA256) })
		state.tables[name] = table
		if table.Known && name != "_fpl_service_schema" {
			for _, row := range table.Rows {
				if !state.accounts[row.text("owner_user_id")] {
					state.unknownOwnerRows++
				}
			}
		}
	}
	ledger := state.tables["_fpl_service_schema"].Rows
	if len(ledger) != len(assetsLedger) {
		return out, assetsInvalid()
	}
	actual := map[int64]assetsMigration{}
	for _, row := range ledger {
		pos, ok := row.Cells["position"].integer()
		if !ok {
			return out, assetsInvalid()
		}
		actual[pos] = assetsMigration{int(pos), row.text("service"), row.text("version"), row.text("checksum")}
	}
	for _, expected := range assetsLedger {
		if actual[int64(expected.Position)] != expected {
			return out, assetsInvalid()
		}
	}
	for _, h := range held {
		if h.verify() != nil {
			return out, assetsInvalid()
		}
	}
	if assetsNoJournal(r.Identity.Path) != nil || assetsNoJournal(r.Assets.Path) != nil {
		return out, assetsInvalid()
	}
	if disk.verify() != nil {
		return out, assetsInvalid()
	}
	state.disk = disk
	retained = true
	return AssetsSnapshot{state: state}, nil
}
func assetsReadManifest(raw []byte) (map[string]assetsManifestEntry, map[string]string, error) {
	if !utf8.Valid(raw) {
		return nil, nil, assetsInvalid()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if credentialsUniqueJSON(d, 0) != nil {
		return nil, nil, assetsInvalid()
	}
	if _, e := d.Token(); e != io.EOF {
		return nil, nil, assetsInvalid()
	}
	var m struct {
		Files    map[string]assetsManifestEntry `json:"files"`
		Symlinks map[string]string              `json:"symlinks"`
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || m.Files == nil || m.Symlinks == nil || len(m.Files) > 250000 || len(m.Symlinks) > 10000 {
		return nil, nil, assetsInvalid()
	}
	var rawManifest struct {
		Files map[string]json.RawMessage `json:"files"`
	}
	if json.Unmarshal(raw, &rawManifest) != nil {
		return nil, nil, assetsInvalid()
	}
	for p, f := range m.Files {
		var fields map[string]json.RawMessage
		if json.Unmarshal(rawManifest.Files[p], &fields) != nil || len(fields) != 3 {
			return nil, nil, assetsInvalid()
		}
		for _, field := range []string{"bytes", "sha256", "mode"} {
			if len(fields[field]) == 0 || bytes.Equal(bytes.TrimSpace(fields[field]), []byte("null")) {
				return nil, nil, assetsInvalid()
			}
		}
		if !assetsRelative(p) || f.Bytes < 0 || !credentialsDigest(f.SHA256) || f.Mode > 0777 {
			return nil, nil, assetsInvalid()
		}
	}
	for p := range m.Symlinks {
		if !assetsRelative(p) {
			return nil, nil, assetsInvalid()
		}
	}
	return m.Files, m.Symlinks, nil
}
func assetsRelative(p string) bool {
	return len(p) <= 4096 && p != "" && p != "." && path.Clean(p) == p && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "\\\x00")
}
func assetsSegment(p string) bool { return assetsRelative(p) && !strings.Contains(p, "/") }
func assetsPathLinked(p string, links map[string]string) bool {
	for current := p; current != "."; current = path.Dir(current) {
		if _, ok := links[current]; ok {
			return true
		}
	}
	return false
}

func assetsNoJournal(p string) error {
	for _, suffix := range []string{"-wal", "-journal"} {
		st, e := os.Lstat(p + suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() || st.Size() != 0 {
			return assetsInvalid()
		}
	}
	return nil
}
func assetsCopyDB(ctx context.Context, h *credentialsHeld, e AssetsFileEvidence, p string) (*credentialsHeld, AssetsFileEvidence, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, AssetsFileEvidence{}, assetsInvalid()
	}
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, digest), io.LimitReader(credentialsContextReader{ctx, h.file}, e.Bytes+1))
	proof := AssetsFileEvidence{Path: p, Bytes: n, SHA256: hex.EncodeToString(digest.Sum(nil))}
	var version unix.Stat_t
	syncErr := f.Sync()
	if unix.Fstat(int(f.Fd()), &version) != nil {
		f.Close()
		return nil, proof, assetsInvalid()
	}
	copyHeld := &credentialsHeld{file: f, path: p, version: version}
	if copyErr != nil || n != e.Bytes || proof.SHA256 != e.SHA256 || syncErr != nil || h.verify() != nil || copyHeld.verify() != nil {
		return copyHeld, proof, assetsInvalid()
	}
	return copyHeld, proof, nil
}
func assetsReadDB(ctx context.Context, p string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: p}
	q := u.Query()
	q.Set("mode", "ro")
	q.Set("immutable", "1")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "trusted_schema(0)")
	u.RawQuery = q.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, assetsInvalid()
	}
	db.SetMaxOpenConns(1)
	fail := func() (*sql.DB, error) { db.Close(); return nil, assetsInvalid() }
	var check string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&check) != nil || check != "ok" {
		return fail()
	}
	rows, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return fail()
	}
	bad := rows.Next()
	e = rows.Err()
	rows.Close()
	if bad || e != nil {
		return fail()
	}
	return db, nil
}
func assetsQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func assetsReadColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, e := db.QueryContext(ctx, "PRAGMA table_xinfo("+assetsQuote(table)+")")
	if e != nil {
		return nil, assetsInvalid()
	}
	defer rows.Close()
	columns := []string{}
	for rows.Next() {
		var cid, notnull, pk, hidden int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &notnull, &def, &pk, &hidden) != nil || hidden != 0 || len(columns) >= 256 {
			return nil, assetsInvalid()
		}
		columns = append(columns, name)
	}
	if rows.Err() != nil || len(columns) == 0 {
		return nil, assetsInvalid()
	}
	return columns, nil
}
func assetsScanFacts(ctx context.Context, db *sql.DB, table string, columns []string, count, total, cells *int, visit func(assetsFact) error) (resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			resultErr = ctx.Err()
		}
	}()
	// Reject oversized rows/cells before database/sql materializes their values.
	sizes := make([]string, len(columns))
	oversized := make([]string, len(columns))
	for i, column := range columns {
		sizes[i] = "coalesce(length(CAST(" + assetsQuote(column) + " AS BLOB)),0)"
		oversized[i] = sizes[i] + ">" + strconv.Itoa(assetsMaxCellBytes)
	}
	rowSize := "(" + strings.Join(sizes, "+") + ")"
	var n, rawBytes, largest, tooLarge int64
	preflight := "SELECT count(*),coalesce(sum(" + rowSize + "),0),coalesce(max(" + rowSize + "),0),coalesce(max(" + strings.Join(oversized, " OR ") + "),0) FROM " + assetsQuote(table)
	if db.QueryRowContext(ctx, preflight).Scan(&n, &rawBytes, &largest, &tooLarge) != nil || tooLarge != 0 || n > int64(assetsMaxRows-*count) || n*int64(len(columns)) > int64(assetsMaxCells-*cells) || largest > assetsMaxRowBytes || rawBytes > int64(assetsMaxStreamBytes-*total) {
		return assetsInvalid()
	}
	selected := make([]string, len(columns))
	for i, c := range columns {
		selected[i] = "CASE WHEN 1 THEN " + assetsQuote(c) + " END"
	}
	var withoutRowID int
	if db.QueryRowContext(ctx, "SELECT wr FROM pragma_table_list WHERE schema='main' AND name=?", table).Scan(&withoutRowID) != nil {
		return assetsInvalid()
	}
	rowID := ""
	if withoutRowID == 0 {
		for _, alias := range []string{"rowid", "_rowid_", "oid"} {
			if !slices.ContainsFunc(columns, func(c string) bool { return strings.EqualFold(c, alias) }) {
				rowID = alias
				break
			}
		}
		if rowID == "" {
			return assetsInvalid()
		}
		selected = append([]string{assetsQuote(rowID)}, selected...)
	}
	rows, e := db.QueryContext(ctx, "SELECT "+strings.Join(selected, ",")+" FROM "+assetsQuote(table))
	if e != nil {
		return assetsInvalid()
	}
	defer rows.Close()
	for rows.Next() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		*cells += len(columns)
		if *cells > assetsMaxCells {
			return assetsInvalid()
		}
		*count++
		if *count > assetsMaxRows {
			return assetsInvalid()
		}
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range dest {
			dest[i] = &values[i]
		}
		var originalRowID int64
		if rowID != "" {
			dest = append([]any{&originalRowID}, dest...)
		}
		if rows.Scan(dest...) != nil {
			return assetsInvalid()
		}
		fact := assetsFact{Table: table, Cells: map[string]assetsCell{}}
		if rowID != "" {
			fact.RowID = &originalRowID
		}
		for i, v := range values {
			var c assetsCell
			size := 0
			switch v := v.(type) {
			case nil:
				c.Type = "null"
			case int64:
				c = assetsCell{"integer", strconv.FormatInt(v, 10)}
				size = 8
			case float64:
				c = assetsCell{"real", fmt.Sprintf("%016x", math.Float64bits(v))}
				size = 8
			case string:
				if len(v) > assetsMaxCellBytes {
					return assetsInvalid()
				}
				c = assetsCell{"text", base64.StdEncoding.EncodeToString([]byte(v))}
				size = len(v)
			case []byte:
				if len(v) > assetsMaxCellBytes {
					return assetsInvalid()
				}
				c = assetsCell{"blob", base64.StdEncoding.EncodeToString(v)}
				size = len(v)
			default:
				return assetsInvalid()
			}
			*total += size
			if size > assetsMaxCellBytes || *total > assetsMaxStreamBytes {
				return assetsInvalid()
			}
			fact.Cells[columns[i]] = c
		}
		raw, e := json.Marshal(struct {
			RowID *int64
			Cells map[string]assetsCell
		}{fact.RowID, fact.Cells})
		if e != nil {
			return assetsInvalid()
		}
		fact.SHA256 = credentialsSHA(raw)
		if err := visit(fact); err != nil {
			return err
		}
	}
	if rows.Err() != nil {
		return assetsInvalid()
	}
	return nil
}
