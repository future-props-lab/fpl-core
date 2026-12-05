package apphost

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const businessTestApp = "test-workshop"

func businessFixture(t *testing.T) (string, map[string][]sqlite.Migration) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := privatefile.JSON(filepath.Join(root, "go-owner.json"), serviceOwner{Schema: 1, Application: businessTestApp, Runtime: "go", Instance: "owned-test-instance"}); err != nil {
		t.Fatal(err)
	}
	registries := map[string][]sqlite.Migration{}
	for _, service := range []string{"assets", "business", "rendering"} {
		migrations := []sqlite.Migration{{ID: "source-001", SQL: `CREATE TABLE originals(id TEXT PRIMARY KEY, ciphertext TEXT NOT NULL); CREATE TABLE receipts(id TEXT PRIMARY KEY, source_id TEXT NOT NULL REFERENCES originals(id), outcome TEXT NOT NULL);`}, {ID: "go-002", SQL: `CREATE TABLE upgrade_marker(id TEXT PRIMARY KEY); INSERT INTO upgrade_marker VALUES('new');`}}
		registries[service] = migrations
		if err := os.Mkdir(filepath.Join(root, service), 0700); err != nil {
			t.Fatal(err)
		}
		db, err := sqlite.Create(context.Background(), filepath.Join(root, service, "service.db"))
		if err != nil {
			t.Fatal(err)
		}
		if err := sqlite.Apply(context.Background(), db, service, migrations[:1]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO originals VALUES('immutable','synthetic-ciphertext'); INSERT INTO receipts VALUES('old-request','immutable','unknown');`); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return root, registries
}
func businessOpen(t *testing.T, root, service string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(root, service, "service.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	return db
}
func businessAssert(t *testing.T, root string, registries map[string][]sqlite.Migration, upgraded bool) {
	t.Helper()
	for service, registry := range registries {
		db := businessOpen(t, root, service)
		if !upgraded {
			registry = registry[:1]
		}
		if err := sqlite.Check(context.Background(), db, service, registry); err != nil {
			db.Close()
			t.Fatal(service, err)
		}
		var ciphertext, outcome string
		err := db.QueryRow(`SELECT o.ciphertext,r.outcome FROM originals o JOIN receipts r ON r.source_id=o.id WHERE r.id='old-request'`).Scan(&ciphertext, &outcome)
		db.Close()
		if err != nil || ciphertext != "synthetic-ciphertext" || outcome != "unknown" {
			t.Fatal("historical original/receipt changed", service, err)
		}
	}
}
func TestBusinessUpgradePreservesHistoryAndPrivateBackups(t *testing.T) {
	root, registries := businessFixture(t)
	if err := UpgradeBusiness(context.Background(), root, businessTestApp, registries); err != nil {
		t.Fatal(err)
	}
	businessAssert(t, root, registries, true)
	record, err := readBusinessUpgrade(root)
	if err != nil || record == nil || record.State != "complete" {
		t.Fatal(record, err)
	}
	for _, item := range record.Databases {
		if err := verifyBusinessBackup(context.Background(), root, record, item); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(root, businessUpgradeBackups, record.ID, item.Service+".db"))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("snapshot permission", err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(root, businessUpgradeRecord))
	if err := UpgradeBusiness(context.Background(), root, businessTestApp, registries); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(root, businessUpgradeRecord))
	if string(before) != string(after) || CheckBusinessUpgrade(root) != nil {
		t.Fatal("no-op changed receipt or left gate closed")
	}
}

func TestBusinessUpgradeRollsBackAllDatabasesOnLaterFailure(t *testing.T) {
	root, registries := businessFixture(t)
	registries["business"][1].SQL = `CREATE TABLE halfway(id TEXT); INSERT INTO missing_table VALUES(1);`
	err := UpgradeBusiness(context.Background(), root, businessTestApp, registries)
	if err == nil || !strings.Contains(err.Error(), "已恢复") {
		t.Fatal("failed migration not reported/restored", err)
	}
	businessAssert(t, root, registries, false)
	if err := CheckBusinessUpgrade(root); err != nil {
		t.Fatal("completed rollback retained startup gate", err)
	}
}

func TestBusinessUpgradeInterruptedStateRequiresExplicitRecovery(t *testing.T) {
	root, registries := businessFixture(t)
	func() {
		defer func() {
			if recover() != "power-cut" {
				t.Fatal("crash not injected")
			}
		}()
		_ = upgradeBusiness(context.Background(), root, businessTestApp, registries, func(string) error { panic("power-cut") })
	}()
	if CheckBusinessUpgrade(root) == nil {
		t.Fatal("mixed schemas could start")
	}
	if err := UpgradeBusiness(context.Background(), root, businessTestApp, registries); err != nil {
		t.Fatal("explicit recovery failed", err)
	}
	businessAssert(t, root, registries, true)
	if err := CheckBusinessUpgrade(root); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, businessUpgradeBackups))
	if err != nil || len(entries) != 2 {
		t.Fatal("original recovery snapshot was removed", err)
	}
}

func TestBusinessUpgradeMissingBackupKeepsGateAndDoesNotPartiallyRestore(t *testing.T) {
	root, registries := businessFixture(t)
	err := upgradeBusiness(context.Background(), root, businessTestApp, registries, func(string) error {
		record, err := readBusinessUpgrade(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, businessUpgradeBackups, record.ID, "rendering.db")); err != nil {
			t.Fatal(err)
		}
		return errors.New("injected failure")
	})
	if err == nil || CheckBusinessUpgrade(root) == nil {
		t.Fatal("failed rollback lost fence", err)
	}
	db := businessOpen(t, root, "assets")
	defer db.Close()
	if err := sqlite.Check(context.Background(), db, "assets", registries["assets"]); err != nil {
		t.Fatal("restored some databases before checking all snapshots", err)
	}
}

func TestBusinessUpgradeRejectsDamagedUnownedAndUnregisteredState(t *testing.T) {
	for _, scenario := range []string{"missing", "empty", "checksum", "unknown", "foreign-key", "symlink", "paused", "unowned", "active"} {
		t.Run(scenario, func(t *testing.T) {
			root, registries := businessFixture(t)
			path := filepath.Join(root, "business", "service.db")
			switch scenario {
			case "missing":
				os.Remove(path)
			case "empty":
				os.WriteFile(path, nil, 0600)
			case "checksum", "unknown", "foreign-key":
				db := businessOpen(t, root, "business")
				query := "UPDATE _fpl_service_schema SET checksum='changed'"
				if scenario == "unknown" {
					query = "INSERT INTO _fpl_service_schema VALUES(1,'business','unknown','unknown')"
				}
				if scenario == "foreign-key" {
					query = "PRAGMA foreign_keys=OFF; DELETE FROM originals"
				}
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
				db.Close()
			case "symlink":
				os.Rename(path, path+".real")
				os.Symlink(path+".real", path)
			case "paused":
				os.WriteFile(filepath.Join(root, ".storage-paused"), []byte("paused"), 0600)
			case "unowned":
				os.Remove(filepath.Join(root, "go-owner.json"))
			case "active":
				lock, err := lifecycle.Acquire(root)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
			}
			if UpgradeBusiness(context.Background(), root, businessTestApp, registries) == nil {
				t.Fatal("invalid state adopted")
			}
			db := businessOpen(t, root, "assets")
			defer db.Close()
			if err := sqlite.Check(context.Background(), db, "assets", registries["assets"][:1]); err != nil {
				t.Fatal("earlier database mutated before full preflight", err)
			}
		})
	}
}

func TestBusinessUpgradeCancellationRestoresOriginals(t *testing.T) {
	root, registries := businessFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	err := upgradeBusiness(ctx, root, businessTestApp, registries, func(string) error {
		cancel()
		return ctx.Err()
	})
	if err == nil {
		t.Fatal("cancelled upgrade succeeded")
	}
	businessAssert(t, root, registries, false)
}

func TestBusinessUpgradeWALProcess(t *testing.T) {
	if os.Getenv("FPL_BUSINESS_UPGRADE_WAL_HELPER") != "1" {
		return
	}
	db, err := sqlite.Open(context.Background(), os.Getenv("FPL_BUSINESS_UPGRADE_WAL_PATH"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_autocheckpoint=0; UPDATE originals SET ciphertext='synthetic-wal-value' WHERE id='immutable'`); err != nil {
		t.Fatal(err)
	}
	// Deliberately leave the connection open, as after process death.
	os.Exit(0)
}

func TestBusinessUpgradeIncludesCommittedUncheckpointedWAL(t *testing.T) {
	root, registries := businessFixture(t)
	path := filepath.Join(root, "assets", "service.db")
	command := exec.Command(os.Args[0], "-test.run=^TestBusinessUpgradeWALProcess$")
	command.Env = append(os.Environ(), "FPL_BUSINESS_UPGRADE_WAL_HELPER=1", "FPL_BUSINESS_UPGRADE_WAL_PATH="+path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	info, err := os.Stat(path + "-wal")
	if err != nil || info.Size() == 0 {
		t.Fatal("fixture did not leave committed WAL", err)
	}
	if err := UpgradeBusiness(context.Background(), root, businessTestApp, registries); err != nil {
		t.Fatal(err)
	}
	record, err := readBusinessUpgrade(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{path, filepath.Join(root, businessUpgradeBackups, record.ID, "assets.db")} {
		db, err := sqlite.Open(context.Background(), candidate, true)
		if err != nil {
			t.Fatal(err)
		}
		var value string
		err = db.QueryRow("SELECT ciphertext FROM originals WHERE id='immutable'").Scan(&value)
		db.Close()
		if err != nil || value != "synthetic-wal-value" {
			t.Fatal("WAL data omitted from current DB or snapshot", err)
		}
	}
}
