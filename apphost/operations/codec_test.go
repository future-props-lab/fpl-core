package operations

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"strings"
	"testing"
)

func TestSessionReplayPreservesResultAndConflicts(t *testing.T) {
	db, scope := fixture(t)
	ctx := context.Background()
	raw := json.RawMessage(`{"nodes":[{"text":"` + strings.Repeat("素材 <&> ", 8000) + `"}],"revision":9007199254740993}`)
	if err := Reserve(ctx, db, scope); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, scope, raw) }); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := db.QueryRow("SELECT result FROM project_operation_receipts").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) >= len(raw)/2 {
		t.Fatal("large operation result body was persisted")
	}
	replay, found, err := Lookup(ctx, db, scope)
	if err != nil || !found {
		t.Fatal(err)
	}
	var expected bytes.Buffer
	_ = json.Compact(&expected, mustMarshal(t, raw))
	if !bytes.Equal(replay, expected.Bytes()) {
		t.Fatal("historical result changed")
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, scope, raw) }); err != nil {
		t.Fatal("identical retry failed", err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, scope, map[string]bool{"changed": true}) }); err == nil {
		t.Fatal("overwrite accepted")
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return EraseResource(ctx, tx, scope.Owner, scope.Kind, scope.Resource, "") }); err != nil {
		t.Fatal(err)
	}
	if _, found, err := Lookup(ctx, db, scope); err == nil || found {
		t.Fatal("erased result replayed")
	}
}
func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestResultCodecExactBytesAndCorruption(t *testing.T) {
	raw := []byte(" { \"value\": \"" + strings.Repeat("historical", 5000) + "\", \"number\": 9007199254740993 } ")
	encoded, err := EncodeResult(raw)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeResult(encoded)
	if err != nil || !bytes.Equal(raw, decoded) {
		t.Fatal("exact bytes lost", err)
	}
	var envelope map[string]compressedResult
	_ = json.Unmarshal(encoded, &envelope)
	for _, kind := range []string{"hash", "length", "data", "limit"} {
		t.Run(kind, func(t *testing.T) {
			c := envelope[compressedKey]
			switch kind {
			case "hash":
				c.SHA256 = strings.Repeat("0", 64)
			case "length":
				c.Bytes--
			case "data":
				c.Data = []byte("broken")
			case "limit":
				c.Bytes = MaxResultBytes + 1
			}
			damaged := mustMarshal(t, map[string]compressedResult{compressedKey: c})
			if _, err := DecodeResult(damaged); err == nil {
				t.Fatal("corruption accepted")
			}
		})
	}
	for _, small := range []string{`{"small":true}`, `{"state":"go_pending"}`, pending, erased} {
		decoded, e := DecodeResult([]byte(small))
		if e != nil || string(decoded) != small {
			t.Fatal("legacy marker changed")
		}
	}
	if _, err := EncodeResult(encoded); err == nil {
		t.Fatal("nested envelope accepted")
	}
}
