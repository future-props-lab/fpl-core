package assets

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"testing"
)

func TestOwnedRegistryExtensionKeepsAssetPrefixAndRequiresExplicitUpgrade(t *testing.T) {
	_, db, root := assetFixture(t)
	ctx := context.Background()
	registry := append(Migrations(), sqlite.Migration{ID: "synthetic-custody-v1", SQL: `CREATE TABLE synthetic_custody(alias TEXT PRIMARY KEY NOT NULL);`})
	if _, err := NewWithMigrations(ctx, db, root, registry); err == nil {
		t.Fatal("open silently accepted missing operational tables")
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='synthetic_custody'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("open created extension", count, err)
	}
	if err := sqlite.Apply(ctx, db, "assets", registry); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWithMigrations(ctx, db, root, registry); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db, root); err == nil {
		t.Fatal("default open silently ignored extended ledger")
	}
	for _, mode := range []string{"missing", "sql", "id"} {
		bad := append([]sqlite.Migration{}, registry...)
		switch mode {
		case "missing":
			bad = bad[1:]
		case "sql":
			bad[0].SQL += "\n-- changed"
		case "id":
			bad[0].ID += "-changed"
		}
		if _, err := NewWithMigrations(ctx, db, root, bad); err == nil {
			t.Fatal("modified original prefix accepted", mode)
		}
	}
}
