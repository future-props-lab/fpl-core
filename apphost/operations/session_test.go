package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSessionResult(t *testing.T, db *sql.DB, s Scope, body any) {
	t.Helper()
	ctx := context.Background()
	if e := Reserve(ctx, db, s); e != nil {
		t.Fatal(e)
	}
	if e := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, s, body) }); e != nil {
		t.Fatal(e)
	}
}
func expired(t *testing.T, db *sql.DB, s Scope) {
	t.Helper()
	_, found, e := Lookup(context.Background(), db, s)
	var f *fault.Error
	if !errors.As(e, &f) || f.Code != "operation_result_expired" || found {
		t.Fatal("expired operation became repeatable", found, e)
	}
}

func TestSessionKeepsOneHundredResultsAndDurableDedupIdentity(t *testing.T) {
	db, first := fixture(t)
	ctx := context.Background()
	for n := 0; n <= SessionResultLimit; n++ {
		s := first
		s.Request = fmt.Sprintf("request-%03d", n)
		writeSessionResult(t, db, s, map[string]any{"revision": n, "text": "private-result"})
	}
	first.Request = "request-000"
	expired(t, db, first)
	latest := first
	latest.Request = fmt.Sprintf("request-%03d", SessionResultLimit)
	if raw, found, e := Lookup(ctx, db, latest); e != nil || !found || !strings.Contains(string(raw), "private-result") {
		t.Fatal(e)
	}
	var total, temporary, persisted int
	db.QueryRow("SELECT count(*) FROM project_operation_receipts").Scan(&total)
	db.QueryRow("SELECT count(*) FROM temp.fpl_session_operation_results").Scan(&temporary)
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name=?", sessionTable).Scan(&persisted)
	if total != SessionResultLimit+1 || temporary != SessionResultLimit || persisted != 0 {
		t.Fatal(total, temporary, persisted)
	}
	wrong := first
	wrong.Fingerprint = strings.Repeat("b", 64)
	if _, _, e := Lookup(ctx, db, wrong); e == nil {
		t.Fatal("expired request lost fingerprint conflict")
	}
	var marker string
	db.QueryRow("SELECT result FROM project_operation_receipts LIMIT 1").Scan(&marker)
	if !IsSessionResult([]byte(marker)) || len(marker) > 256 || strings.Contains(marker, "private-result") {
		t.Fatal("body persisted", marker)
	}
	e := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, e := tx.Exec("INSERT INTO business VALUES('repeated','must roll back')"); e != nil {
			return e
		}
		return Record(ctx, tx, first, map[string]any{"revision": 0, "text": "private-result"})
	})
	if e == nil {
		t.Fatal("expired operation could run again")
	}
	var rows int
	db.QueryRow("SELECT count(*) FROM business").Scan(&rows)
	if rows != 0 {
		t.Fatal("repeated side effect committed")
	}
	// The same resource ID in another account must not evict or reveal this owner.
	other := latest
	other.Owner = "other-owner"
	writeSessionResult(t, db, other, map[string]bool{"other": true})
	if raw, found, e := Lookup(ctx, db, latest); e != nil || !found || strings.Contains(string(raw), "other") {
		t.Fatal("cross-account cache", e)
	}
}

func TestClosingDatabaseDropsBodiesButPreservesCompletionMarker(t *testing.T) {
	db, s := fixture(t)
	ctx := context.Background()
	secret := "SESSION_BODY_NEVER_WRITTEN_TO_DISK_" + strings.Repeat("only-in-memory", 300)
	writeSessionResult(t, db, s, map[string]string{"text": secret})
	var path string
	rows, e := db.Query("PRAGMA database_list")
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var seq int
		var name, p string
		rows.Scan(&seq, &name, &p)
		if name == "main" {
			path = p
		}
	}
	rows.Close()
	for _, suffix := range []string{"", "-wal"} {
		raw, e := os.ReadFile(path + suffix)
		if e == nil && strings.Contains(string(raw), "SESSION_BODY_NEVER_WRITTEN_TO_DISK_") {
			t.Fatal("session result leaked into main storage")
		}
	}
	if e := db.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := sqlite.Open(ctx, filepath.Clean(path), false)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	expired(t, reopened, s)
	if e := PrepareSession(ctx, reopened); e != nil {
		t.Fatal(e)
	}
	if e := Reserve(ctx, reopened, s); e != nil {
		t.Fatal(e)
	}
	expired(t, reopened, s)
	var count int
	reopened.QueryRow("SELECT count(*) FROM project_operation_receipts").Scan(&count)
	if count != 1 {
		t.Fatal("completion marker disappeared")
	}
}

func TestByteEvictionAndRollbackShareTheBusinessTransaction(t *testing.T) {
	db, s := fixture(t)
	ctx := context.Background()
	writeSessionResult(t, db, s, map[string]string{"text": "first"})
	next := s
	next.Request = "next"
	writeSessionResult(t, db, next, map[string]string{"text": "second"})
	if e := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return trimSessionBytes(ctx, tx, 0) }); e != nil {
		t.Fatal(e)
	}
	expired(t, db, s)
	expired(t, db, next)
	pending := s
	pending.Request = "rolled-back"
	if e := Reserve(ctx, db, pending); e != nil {
		t.Fatal(e)
	}
	rollback := errors.New("synthetic rollback")
	e := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if e := Record(ctx, tx, pending, map[string]bool{"must_not_replay": true}); e != nil {
			return e
		}
		return rollback
	})
	if !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	if _, found, e := Lookup(ctx, db, pending); e != nil || found {
		t.Fatal("rolled-back memory result replayed", e)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM temp.fpl_session_operation_results").Scan(&count)
	if count != 0 {
		t.Fatal("rolled-back body retained")
	}
}

func TestLegacyRetirementPreservesReservationsAndUnfinishedUploads(t *testing.T) {
	db, s := fixture(t)
	ctx := context.Background()
	rows := []string{`{"old_canvas":{"nodes":[1,2]}}`, pending, erased, `{"schema_version":1,"kind":"material-upload","state":"pending"}`, `{"state":"completed","canvas":{"nodes":[]}}`}
	for n, raw := range rows {
		if _, e := db.Exec("INSERT INTO project_operation_receipts VALUES(?,?,?,?,?,?,?)", s.Owner, s.Kind, s.Resource, fmt.Sprintf("old-%d", n), s.Fingerprint, raw, "2026-01-01"); e != nil {
			t.Fatal(e)
		}
	}
	count, e := RetireLegacyResults(ctx, db)
	if e != nil || count != 2 {
		t.Fatal(count, e)
	}
	for n := range rows {
		var raw string
		db.QueryRow("SELECT result FROM project_operation_receipts WHERE request_id=?", fmt.Sprintf("old-%d", n)).Scan(&raw)
		if n == 0 || n == 4 {
			if !IsSessionResult([]byte(raw)) {
				t.Fatal("completed body retained")
			}
		} else if raw != rows[n] {
			t.Fatal("unfinished state changed")
		}
	}
	// A corrupt later record must roll back retirement of every earlier row.
	db.Exec("UPDATE project_operation_receipts SET result=? WHERE request_id='old-0'", rows[0])
	db.Exec("UPDATE project_operation_receipts SET result='null' WHERE request_id='old-4'")
	if _, e := RetireLegacyResults(ctx, db); e == nil {
		t.Fatal("corrupt historical result accepted")
	}
	var raw string
	db.QueryRow("SELECT result FROM project_operation_receipts WHERE request_id='old-0'").Scan(&raw)
	if raw != rows[0] {
		t.Fatal("failed maintenance partially discarded history")
	}
}

func TestWindowCloseClearsOnlyTheClosingOwnersMemory(t *testing.T) {
	db, s := fixture(t)
	ctx := context.Background()
	writeSessionResult(t, db, s, map[string]string{"text": "first account"})
	other := s
	other.Owner = "other-account"
	writeSessionResult(t, db, other, map[string]string{"text": "other account"})
	if e := ClearSessionOwner(ctx, db, s.Owner); e != nil {
		t.Fatal(e)
	}
	expired(t, db, s)
	if _, found, e := Lookup(ctx, db, other); e != nil || !found {
		t.Fatal("closing one window erased another account", e)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM project_operation_receipts").Scan(&count)
	if count != 2 {
		t.Fatal("close deleted durable dedup markers")
	}
	if e := ClearSessionOwner(ctx, db, other.Owner); e != nil {
		t.Fatal(e)
	}
	if exists, e := hasSessionTable(ctx, db); e != nil || exists {
		t.Fatal("last window kept allocated result table", e)
	}
	expired(t, db, other)
}
