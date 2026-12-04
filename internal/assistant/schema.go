// Package assistant owns the shared account assistant's durable records. App
// project facts remain behind provider interfaces, never sibling database reads.
package assistant

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"

	"github.com/future-props-lab/fpl-kit/sqlite"
)

//go:embed source-schema.json
var schema []byte

// Migrations preserves the original service sequence and exact SQL. The Core
// component has its own ledger namespace and does not share model-test chats.
func Migrations() []sqlite.Migration {
	var out []sqlite.Migration
	if err := json.Unmarshal(schema, &out); err != nil {
		panic(err)
	}
	return out
}
func Initialize(ctx context.Context, db *sql.DB) error {
	return sqlite.Apply(ctx, db, "amadeus", Migrations())
}
func Check(ctx context.Context, db *sql.DB) error {
	return sqlite.Check(ctx, db, "amadeus", Migrations())
}
