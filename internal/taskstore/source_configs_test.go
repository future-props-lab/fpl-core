package taskstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func sourceConfigsFixture() SourceCatalogConfigs {
	return SourceCatalogConfigs{Binding: SourceCatalogBinding{SourceOwner: "synthetic-source", TargetAccount: "synthetic-target", SourceRevision: strings.Repeat("a", 40), ManifestSHA256: strings.Repeat("a", 64), ModelsSHA256: strings.Repeat("b", 64), IdentitySHA256: strings.Repeat("c", 64), SnapshotSHA256: strings.Repeat("d", 64), SelectionSHA256: strings.Repeat("e", 64), CredentialsSHA256: strings.Repeat("f", 64), TargetKeyDomain: strings.Repeat("1", 64)}, PlanSHA256: strings.Repeat("2", 64), Rows: []SourceCatalogConfig{{"catalog", 9007199254740993, json.RawMessage(`{"providers":[],"future":{"number":9007199254740993,"whole":1.0,"html":"<中文>&"}}`)}, {"connections", 9007199254740993, json.RawMessage(`[]`)}, {"defaults", 9007199254740994, json.RawMessage(`{}`)}}, RetiredArchive: json.RawMessage(`{"state":"planned-readonly","future":9007199254740993}`)}
}
func TestSourceCatalogImportConfigsPreservesRevisionAndPrivateIntentAcrossRestart(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	in := sourceConfigsFixture()
	first, err := s.ImportConfigsOnce(ctx, in)
	if err != nil || first.State != "committed" {
		t.Fatal(err)
	}
	value, err := s.Config(ctx, "catalog", nil)
	if err != nil || value.Revision != 9007199254740993 || string(value.Value) != string(in.Rows[0].Value) {
		t.Fatal("original revision/JSON changed", err)
	}
	path := filepath.Join(root, sourceCatalogIntentDirectory, "frozen", "intent.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0600 {
		t.Fatal("private intent mode")
	}
	s.Close()
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	changedRandom := in
	changedRandom.PlanSHA256 = strings.Repeat("3", 64)
	changedRandom.Rows = append([]SourceCatalogConfig{}, in.Rows...)
	changedRandom.Rows[0].Value = json.RawMessage(`{"would":"overwrite"}`)
	again, err := reopened.ImportConfigsOnce(ctx, changedRandom)
	if err != nil || again != first {
		t.Fatal("same binding did not retain frozen original", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("retry rewrote encrypted artifact")
	}
	wrong := in.Binding
	wrong.TargetKeyDomain = strings.Repeat("4", 64)
	if _, err = reopened.SourceCatalogImport(ctx, wrong); err == nil {
		t.Fatal("foreign target domain adopted receipt")
	}
}
func TestSourceCatalogImportConfigsSQLFaultsKeepFrozenIntentForExplicitRetry(t *testing.T) {
	for _, mode := range []string{"ignore", "rewrite", "abort", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			in := sourceConfigsFixture()
			trigger := `CREATE TRIGGER deny_source BEFORE INSERT ON configs WHEN NEW.id='defaults' BEGIN SELECT RAISE(IGNORE); END`
			switch mode {
			case "rewrite":
				trigger = `CREATE TRIGGER deny_source AFTER INSERT ON configs WHEN NEW.id='defaults' BEGIN UPDATE configs SET revision=5 WHERE id=NEW.id; END`
			case "abort":
				trigger = `CREATE TRIGGER deny_source BEFORE INSERT ON configs WHEN NEW.id='defaults' BEGIN SELECT RAISE(ABORT,'synthetic'); END`
			case "unknown":
				trigger = `CREATE TABLE source_guard_parent(id TEXT PRIMARY KEY);CREATE TABLE source_guard_child(id TEXT REFERENCES source_guard_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER deny_source AFTER INSERT ON configs WHEN NEW.id='defaults' BEGIN INSERT INTO source_guard_child VALUES('missing'); END`
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			out, err := s.ImportConfigsOnce(ctx, in)
			if err == nil || out.State == "committed" {
				t.Fatal("false commit", err)
			}
			if mode == "unknown" {
				var unknown *sqlite.CommitError
				if !errors.As(err, &unknown) {
					t.Fatal(err)
				}
			}
			var count int
			s.db.QueryRow(`SELECT count(*) FROM configs`).Scan(&count)
			if count != 0 {
				t.Fatal("partial catalog escaped transaction")
			}
			state, err := s.SourceCatalogImport(ctx, in.Binding)
			if err != nil || state == nil || state.Receipt.State != "pending" {
				t.Fatal("lost pending fact", err)
			}
			s.db.Exec(`DROP TRIGGER deny_source`)
			s.Close()
			next, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if done, err := next.ImportConfigsOnce(ctx, in); err != nil || done.State != "committed" {
				t.Fatal("exact local retry failed", err)
			}
		})
	}
}
func TestSourceCatalogImportConfigsRejectsUnknownUsedTargetsAndArbitraryKeys(t *testing.T) {
	for _, mode := range []string{"used", "empty-component", "corrupt", "link", "mode", "arbitrary-key", "negative-revision", "changed-owner"} {
		t.Run(mode, func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			in := sourceConfigsFixture()
			switch mode {
			case "used":
				s.SaveConfig(ctx, "existing", json.RawMessage(`true`), 0)
			case "empty-component":
				os.Mkdir(filepath.Join(root, sourceCatalogIntentDirectory), 0700)
			case "arbitrary-key":
				in.Rows = append(in.Rows, SourceCatalogConfig{"execute-command", 0, json.RawMessage(`true`)})
			case "negative-revision":
				in.Rows[0].Revision = -1
			default:
				if _, err := s.ImportConfigsOnce(ctx, in); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, sourceCatalogIntentDirectory, "frozen", "intent.json")
				switch mode {
				case "corrupt":
					os.WriteFile(path, []byte(`{}`), 0600)
				case "link":
					os.Remove(path)
					os.Symlink(filepath.Join(root, "core.sqlite3"), path)
				case "mode":
					os.Chmod(path, 0644)
				case "changed-owner":
					in.Binding.SourceOwner = "foreign-source"
				}
			}
			if _, err := s.ImportConfigsOnce(ctx, in); err == nil {
				t.Fatal("unsafe target accepted", mode)
			}
		})
	}
}
func TestSourceCatalogImportConfigsConcurrentFirstPublicationIsOneImmutableArtifact(t *testing.T) {
	s, _ := testStore(t)
	in := sourceConfigsFixture()
	var wg sync.WaitGroup
	out := make(chan SourceConfigsReceipt, 8)
	fail := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.ImportConfigsOnce(context.Background(), in)
			if err != nil {
				fail <- err
			} else {
				out <- r
			}
		}()
	}
	wg.Wait()
	close(out)
	close(fail)
	for err := range fail {
		t.Fatal(err)
	}
	var first *SourceConfigsReceipt
	for r := range out {
		if first == nil {
			copy := r
			first = &copy
		} else if r != *first {
			t.Fatal("concurrent receipts diverged")
		}
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM configs`).Scan(&n)
	if n != 5 {
		t.Fatal("duplicate rows", n)
	}
}
