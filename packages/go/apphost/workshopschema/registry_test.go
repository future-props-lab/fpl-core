package workshopschema_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/workshopschema"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func baseline(t *testing.T, prefix []sqlite.Migration) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string][]sqlite.Migration{
		"assets": prefix,
		"studio": {{ID: "001_studio", SQL: "CREATE TABLE projects (id TEXT PRIMARY KEY)"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFrozenPrefixAndIndependentApplicationExtensions(t *testing.T) {
	shared := assets.Migrations()
	raw := baseline(t, shared[:21])
	first := workshopschema.MustRegistries(raw)
	if !slices.Equal(first["assets"], shared) {
		t.Fatal("missing shared migrations")
	}
	first["assets"][0].SQL = "modified"
	first["studio"][0].ID = "modified"
	first["studio"] = append(first["studio"], sqlite.Migration{ID: "002_app"})
	second := workshopschema.MustRegistries(raw)
	if !slices.Equal(second["assets"], shared) || len(second["studio"]) != 1 || second["studio"][0].ID != "001_studio" {
		t.Fatal("mutation escaped one registry")
	}
}

func TestRejectInvalidAssetsBaseline(t *testing.T) {
	shared := assets.Migrations()
	changedID := slices.Clone(shared[:21])
	changedID[0].ID = "other"
	changedSQL := slices.Clone(shared[:21])
	changedSQL[20].SQL += " "
	for name, raw := range map[string][]byte{
		"malformed": []byte("{"),
		"missing":   []byte("{}"),
		"truncated": baseline(t, shared[:20]),
		"unknown":   baseline(t, append(shared, sqlite.Migration{ID: "unowned"})),
		"id":        baseline(t, changedID),
		"sql":       baseline(t, changedSQL),
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("invalid baseline accepted")
				}
			}()
			workshopschema.MustRegistries(raw)
		})
	}
}

func stagingRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestInitializeChecksAllServiceDirectoriesBeforeCreatingAny(t *testing.T) {
	ctx := t.Context()
	root := stagingRoot(t)
	registry := workshopschema.MustRegistries(baseline(t, assets.Migrations()[:21]))
	old := filepath.Join(root, "studio")
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(old, "service.db")
	if err := os.WriteFile(saved, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := workshopschema.Initialize(ctx, root, registry); !os.IsExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "assets")); !os.IsNotExist(err) {
		t.Fatal("partially initialized earlier service", err)
	}
	if got, err := os.ReadFile(saved); err != nil || string(got) != "existing" {
		t.Fatal("touched existing file", err)
	}
}

func TestOpenRequiresExistingExactServiceHistory(t *testing.T) {
	ctx := t.Context()
	root := stagingRoot(t)
	registry := workshopschema.MustRegistries(baseline(t, assets.Migrations()[:21]))
	openFails := func(service string) {
		t.Helper()
		if db, err := workshopschema.Open(ctx, root, service, registry); err == nil {
			db.Close()
			t.Fatal("unexpected open", service)
		}
	}
	openFails("studio")
	if err := os.WriteFile(filepath.Join(root, "identity.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := workshopschema.Initialize(ctx, root, registry); err != nil {
		t.Fatal(err)
	}
	openFails("unknown")
	original := registry["studio"]
	registry["studio"] = append(original, sqlite.Migration{ID: "002_new", SQL: "DROP TABLE projects"})
	openFails("studio")
	registry["studio"] = original
	db, err := workshopschema.Open(ctx, root, "studio", registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO projects VALUES ('synthetic')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE _fpl_service_schema SET checksum='invalid'"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	openFails("studio")
}

func TestServiceNamesAreSingleLocalComponents(t *testing.T) {
	root := stagingRoot(t)
	for _, name := range []string{"", ".", "..", "a/b", "a\\b", "/absolute", "../studio", "a\x00b"} {
		registry := map[string][]sqlite.Migration{name: {{ID: "one", SQL: "CREATE TABLE t (id INTEGER)"}}}
		if err := workshopschema.Initialize(t.Context(), root, registry); err == nil {
			t.Fatalf("accepted %q", name)
		}
		if db, err := workshopschema.Open(t.Context(), root, name, registry); err == nil {
			db.Close()
			t.Fatalf("opened %q", name)
		}
	}
}
