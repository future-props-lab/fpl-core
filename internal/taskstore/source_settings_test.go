package taskstore

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func sourceSettingsFixture() SourceSettingsInput {
	b := sourceConfigsFixture().Binding
	return SourceSettingsInput{Binding: b, Values: map[string]json.RawMessage{"temporary_upload_url": json.RawMessage(`"https://generic.invalid/path?key=%2F&empty="`), "autodl_temporary_upload_url": json.RawMessage(`""`)}, ArchiveSHA256: sourceConfigHash([]byte("maintenance-archive"))}
}
func TestSourceSettingsOncePreservesModelsAndExactURLValues(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.ImportConfigsOnce(ctx, sourceConfigsFixture()); err != nil {
		t.Fatal(err)
	}
	in := sourceSettingsFixture()
	r, err := s.ImportSourceSettingsOnce(ctx, in)
	if err != nil || r.State != "committed" {
		t.Fatal(err)
	}
	c, err := s.Config(ctx, "catalog", nil)
	if err != nil || c.Revision != 9007199254740993 {
		t.Fatal("model catalog changed")
	}
	values, err := s.Config(ctx, "settings", nil)
	if err != nil || values.Revision != 0 {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	json.Unmarshal(values.Value, &got)
	if string(got["temporary_upload_url"]) != string(in.Values["temporary_upload_url"]) || string(got["autodl_temporary_upload_url"]) != `""` {
		t.Fatal("query/empty/presence changed")
	}
	again, err := s.ImportSourceSettingsOnce(ctx, in)
	if err != nil || again != r {
		t.Fatal("same source not idempotent", err)
	}
	in.Values["temporary_upload_url"] = json.RawMessage(`"https://other.invalid"`)
	if _, err = s.ImportSourceSettingsOnce(ctx, in); err == nil {
		t.Fatal("changed source settings overwritten")
	}
}
func TestSourceSettingsUnknownCommitAndFaultsLeaveNoPartialValues(t *testing.T) {
	for _, mode := range []string{"ignore", "rewrite", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, root := testStore(t)
			in := sourceSettingsFixture()
			ctx := context.Background()
			trigger := `CREATE TRIGGER deny_settings BEFORE INSERT ON configs WHEN NEW.id='_go_source_settings_import_v1' BEGIN SELECT RAISE(IGNORE); END`
			if mode == "rewrite" {
				trigger = `CREATE TRIGGER deny_settings AFTER INSERT ON configs WHEN NEW.id='settings' BEGIN UPDATE configs SET value='{}' WHERE id='settings'; END`
			}
			if mode == "unknown" {
				trigger = `CREATE TABLE settings_parent(id TEXT PRIMARY KEY);CREATE TABLE settings_child(id TEXT REFERENCES settings_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER deny_settings AFTER INSERT ON configs WHEN NEW.id='settings' BEGIN INSERT INTO settings_child VALUES('missing'); END`
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			r, err := s.ImportSourceSettingsOnce(ctx, in)
			if err == nil || r.State == "committed" {
				t.Fatal("false success", err)
			}
			if mode == "unknown" {
				var unknown *sqlite.CommitError
				if !errors.As(err, &unknown) {
					t.Fatal(err)
				}
			}
			var n int
			s.db.QueryRow(`SELECT count(*) FROM configs`).Scan(&n)
			if n != 0 {
				t.Fatal("partial write")
			}
			s.db.Exec(`DROP TRIGGER deny_settings`)
			s.Close()
			next, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if _, err = next.ImportSourceSettingsOnce(ctx, in); err != nil {
				t.Fatal("stable retry failed", err)
			}
		})
	}
}
func TestSourceSettingsExistingAccountValuesAndArbitraryKeysAreNotAdopted(t *testing.T) {
	for _, mode := range []string{"old-settings", "arbitrary", "wrong-type", "null", "absent"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			in := sourceSettingsFixture()
			ctx := context.Background()
			switch mode {
			case "old-settings":
				s.SaveConfig(ctx, "settings", json.RawMessage(`{"temporary_upload_url":"https://old.invalid"}`), 0)
			case "arbitrary":
				in.Values["security.secrets_key"] = json.RawMessage(`"forbidden"`)
			case "wrong-type":
				in.Values["temporary_upload_url"] = json.RawMessage(`false`)
			case "null":
				in.Values["temporary_upload_url"] = json.RawMessage(`null`)
			case "absent":
				in.Values = map[string]json.RawMessage{}
			}
			_, err := s.ImportSourceSettingsOnce(ctx, in)
			if mode == "absent" {
				if err != nil {
					t.Fatal(err)
				}
				cfg, _ := s.Config(ctx, "settings", nil)
				if string(cfg.Value) != "{}" {
					t.Fatal("invented defaults")
				}
				return
			}
			if err == nil {
				t.Fatal("unsafe settings accepted")
			}
		})
	}
}
func TestSourceSettingsConcurrentReceiptIsExactlyOnce(t *testing.T) {
	s, _ := testStore(t)
	in := sourceSettingsFixture()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.ImportSourceSettingsOnce(context.Background(), in); err != nil {
				t.Error("concurrent settings failed", err)
			}
		}()
	}
	wg.Wait()
	var n int
	s.db.QueryRow(`SELECT count(*) FROM configs`).Scan(&n)
	if n != 3 {
		t.Fatal("duplicate rows", n)
	}
}
