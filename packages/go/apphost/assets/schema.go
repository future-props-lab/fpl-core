package assets

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

//go:embed schema.json
var schema []byte

// Migrations returns the public component's frozen, registered SQL sequence.
func Migrations() []sqlite.Migration {
	var value []sqlite.Migration
	if err := json.Unmarshal(schema, &value); err != nil {
		panic(err)
	}
	return append(value, sqlite.Migration{ID: "0022_go_upload_receipts", SQL: `
CREATE TABLE asset_upload_receipts (
    id TEXT NOT NULL PRIMARY KEY,
    owner_user_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    asset_id TEXT NOT NULL,
    result JSON NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX ix_asset_upload_receipts_owner ON asset_upload_receipts(owner_user_id);
`})
}
func Check(ctx context.Context, db *sql.DB) error {
	return sqlite.Check(ctx, db, "assets", Migrations())
}
