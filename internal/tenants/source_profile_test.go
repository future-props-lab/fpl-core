package tenants

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const sourceProfileAccount = "synthetic-import-account"

func sourceProfileFixture(t *testing.T) (string, string, string) {
	t.Helper()
	ctx := context.Background()
	root, m := sourceGateFixture(t)
	digest := strings.Repeat("a", 64)
	if err := privatefile.JSON(filepath.Join(root, "owner.json"), sourceProfileOwner{1, "fpl-core", "go", "synthetic-instance", true}); err != nil {
		t.Fatal(err)
	}
	if err := m.PrepareMigration(ctx, protocol.Account{ID: sourceProfileAccount}, digest); err != nil {
		t.Fatal(err)
	}
	return root, sourceProfileAccount, digest
}
func sourceProfileOpen(t *testing.T, root, id, sha string) *SourceImportProfile {
	t.Helper()
	p, err := OpenSourceImportProfile(context.Background(), root, id, sha)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}
func TestSourceProfileImportExistingTargetCipherAndNoRuntime(t *testing.T) {
	ctx := context.Background()
	root, id, digest := sourceProfileFixture(t)
	base := filepath.Join(root, "accounts", key(id))
	target, err := secrets.Load(filepath.Join(base, "access"))
	if err != nil {
		t.Fatal(err)
	}
	gateBefore, _ := os.ReadFile(filepath.Join(root, "provisioning", sourceImportGateName))
	intentBefore, _ := os.ReadFile(filepath.Join(root, "provisioning", key(id)+".json"))
	// A running historical task must remain a fact, not be recovered/interrupted.
	db, err := sqlite.Open(ctx, filepath.Join(base, "state", "core.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"old-task","status":"running","request":{},"created_at":1,"updated_at":1}`
	if _, err = db.Exec(`INSERT INTO tasks VALUES('old-task','old-scope','old-request','old-fingerprint','running',?)`, raw); err != nil {
		t.Fatal(err)
	}
	db.Close()
	p := sourceProfileOpen(t, root, id, digest)
	err = p.WithStores(ctx, func(s *taskstore.Store, c *secrets.Cipher, i *integrationstorage.Store) error {
		if err := p.CheckStaging(ctx); err != nil {
			return err
		}
		sealed, err := c.Encrypt("synthetic target domain")
		if err != nil {
			return err
		}
		plain, err := target.Decrypt(sealed)
		if err != nil || plain != "synthetic target domain" {
			t.Fatal("wrong target cipher domain")
		}
		task, err := s.Task(ctx, "old-task")
		if err != nil || task.Status != "running" {
			t.Fatal("opening recovered historical task", err)
		}
		if err := i.RequireEmpty(ctx); err != nil {
			return err
		}
		_, err = s.SaveConfig(ctx, "synthetic-import", json.RawMessage(`{"preserved":9007199254740993}`), 0)
		return errors.Join(err, p.CheckStaging(ctx))
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(p); err == nil {
		t.Fatal("private capability serialized")
	}
	if fmt.Sprintf("%+v", p) != "[private source import profile]" || fmt.Sprintf("%#v", *p) != "[private source import profile]" {
		t.Fatal("private capability formatted")
	}
	copyHandle := *p
	p.Close()
	if !errors.Is(copyHandle.CheckStaging(ctx), ErrSourceProfileInvalid) {
		t.Fatal("copied handle survived close")
	}
	if !errors.Is(p.CheckStaging(ctx), ErrSourceProfileInvalid) {
		t.Fatal("closed profile valid")
	}
	replay := sourceProfileOpen(t, root, id, digest)
	if err := replay.WithStores(ctx, func(s *taskstore.Store, _ *secrets.Cipher, _ *integrationstorage.Store) error {
		saved, err := s.Config(ctx, "synthetic-import", nil)
		if string(saved.Value) != `{"preserved":9007199254740993}` {
			t.Fatal("existing config not preserved")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	gateAfter, _ := os.ReadFile(filepath.Join(root, "provisioning", sourceImportGateName))
	intentAfter, _ := os.ReadFile(filepath.Join(root, "provisioning", key(id)+".json"))
	if string(gateBefore) != string(gateAfter) || string(intentBefore) != string(intentAfter) {
		t.Fatal("staging gate activated or changed")
	}
}

func TestSourceProfileRejectInvalidExistingRoots(t *testing.T) {
	cases := []string{"wrong-source", "wrong-account", "empty-source", "upper-source", "missing-owner", "wrong-owner", "unknown-owner", "paused", "missing-gate", "corrupt-gate", "ready", "first-admin", "wrong-profile", "missing-key", "bad-key", "missing-db", "missing-integrations", "symlink-profile", "symlink-db", "hardlink-key", "symlink-wal", "wide-permissions", "active-lock"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			root, id, sha := sourceProfileFixture(t)
			base := filepath.Join(root, "accounts", key(id))
			switch name {
			case "wrong-source":
				sha = strings.Repeat("b", 64)
			case "wrong-account":
				id = "another-account"
			case "empty-source":
				sha = ""
			case "upper-source":
				sha = strings.Repeat("A", 64)
			case "missing-owner":
				os.Remove(filepath.Join(root, "owner.json"))
			case "wrong-owner":
				privatefile.JSON(filepath.Join(root, "owner.json"), sourceProfileOwner{1, "other", "go", "i", true})
			case "unknown-owner":
				privatefile.Write(filepath.Join(root, "owner.json"), []byte(`{"schema_version":1,"service":"fpl-core","runtime":"go","instance":"i","unknown":true}`))
			case "paused":
				os.WriteFile(filepath.Join(root, ".storage-paused"), nil, 0600)
			case "missing-gate":
				os.Remove(filepath.Join(root, "provisioning", sourceImportGateName))
			case "corrupt-gate":
				privatefile.Write(filepath.Join(root, "provisioning", sourceImportGateName), []byte(`{"schema_version":1,"schema_version":1}`))
			case "ready":
				privatefile.JSON(filepath.Join(root, "provisioning", key(id)+".json"), intent{1, id, "ready", sha})
			case "first-admin":
				privatefile.JSON(filepath.Join(root, "provisioning", key(id)+".json"), intent{1, id, "prepared", "first-admin"})
			case "wrong-profile":
				privatefile.JSON(filepath.Join(base, "profile.json"), profile{1, "another-account"})
			case "missing-key":
				os.Remove(filepath.Join(base, "access", "secret.key"))
			case "bad-key":
				privatefile.Write(filepath.Join(base, "access", "secret.key"), []byte("bad synthetic key"))
			case "missing-db":
				os.Remove(filepath.Join(base, "state", "core.sqlite3"))
			case "missing-integrations":
				os.Remove(filepath.Join(base, "integrations", "integrations.sqlite3"))
			case "symlink-profile":
				os.Rename(base, base+"-moved")
				os.Symlink(base+"-moved", base)
			case "symlink-db":
				path := filepath.Join(base, "state", "core.sqlite3")
				os.Rename(path, path+"-moved")
				os.Symlink(path+"-moved", path)
			case "hardlink-key":
				os.Link(filepath.Join(base, "access", "secret.key"), filepath.Join(root, "synthetic-linked-key"))
			case "symlink-wal":
				os.Symlink(filepath.Join(base, "access", "secret.key"), filepath.Join(base, "state", "core.sqlite3-wal"))
			case "wide-permissions":
				os.Chmod(filepath.Join(base, "access"), 0755)
			case "active-lock":
				lock, err := lifecycle.Acquire(root)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
			}
			p, err := OpenSourceImportProfile(context.Background(), root, id, sha)
			if p != nil {
				p.Close()
			}
			if !errors.Is(err, ErrSourceProfileInvalid) {
				t.Fatalf("unsafe root accepted: %v", err)
			}
		})
	}
}

func TestSourceProfilePostCommitChecksAndFDReplacements(t *testing.T) {
	for _, name := range []string{"gate", "intent", "key", "directory", "database", "paused", "lock"} {
		t.Run(name, func(t *testing.T) {
			root, id, sha := sourceProfileFixture(t)
			p := sourceProfileOpen(t, root, id, sha)
			base := filepath.Join(root, "accounts", key(id))
			sentinel := errors.New("synthetic commit acknowledgement unknown")
			err := p.WithStores(context.Background(), func(_ *taskstore.Store, _ *secrets.Cipher, _ *integrationstorage.Store) error {
				var path string
				switch name {
				case "gate":
					path = filepath.Join(root, "provisioning", sourceImportGateName)
				case "intent":
					path = filepath.Join(root, "provisioning", key(id)+".json")
				case "key":
					path = filepath.Join(base, "access", "secret.key")
				case "database":
					path = filepath.Join(base, "state", "core.sqlite3")
				case "lock":
					path = filepath.Join(root, ".service.lock")
				case "directory":
					if err := os.Rename(base, base+"-moved"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(base+"-moved", base); err != nil {
						t.Fatal(err)
					}
					return sentinel
				case "paused":
					if err := os.WriteFile(filepath.Join(root, ".storage-paused"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					return sentinel
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := privatefile.Write(path, data); err != nil {
					t.Fatal(err)
				}
				return sentinel
			})
			if !errors.Is(err, sentinel) || !errors.Is(err, ErrSourceProfileInvalid) {
				t.Fatal("post-write uncertainty/binding lost", err)
			}
		})
	}
}

func TestSourceProfileCloseWaitsWithoutReentrantCheckDeadlock(t *testing.T) {
	root, id, sha := sourceProfileFixture(t)
	p := sourceProfileOpen(t, root, id, sha)
	entered, proceed := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- p.WithStores(context.Background(), func(_ *taskstore.Store, _ *secrets.Cipher, _ *integrationstorage.Store) error {
			close(entered)
			<-proceed
			return p.CheckStaging(context.Background())
		})
	}()
	<-entered
	if err := p.WithStores(context.Background(), func(*taskstore.Store, *secrets.Cipher, *integrationstorage.Store) error {
		t.Error("concurrent callback called")
		return nil
	}); !errors.Is(err, ErrSourceProfileBusy) {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	deadline := time.Now().Add(time.Second)
	for !p.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	select {
	case <-closed:
		t.Fatal("closed live stores")
	default:
	}
	close(proceed)
	select {
	case err := <-result:
		if !errors.Is(err, ErrSourceProfileInvalid) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callback check deadlocked")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close deadlocked")
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal("service lease not released", err)
	}
	lock.Close()
}

func TestSourceProfileCancelledAndMissingDoesNotInitialize(t *testing.T) {
	root, id, sha := sourceProfileFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p, err := OpenSourceImportProfile(ctx, root, id, sha); p != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled open accepted")
	}
	missing := filepath.Join(root, "absent")
	if p, err := OpenSourceImportProfile(context.Background(), missing, id, sha); p != nil || err == nil {
		t.Fatal("missing root adopted")
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Fatal("missing root created")
	}
	p := sourceProfileOpen(t, root, id, sha)
	if err := p.WithStores(ctx, func(*taskstore.Store, *secrets.Cipher, *integrationstorage.Store) error {
		t.Error("cancelled callback called")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// This is a real Identity importer -> PrepareMigration fixture, not a manually
// manufactured identity import receipt. Only the frozen synthetic users row is
// populated; all original schema/ledger tables are the provider's registry.
func TestSourceProfileAfterRealSyntheticIdentityImport(t *testing.T) {
	ctx := context.Background()
	root, m := sourceGateFixture(t)
	if err := privatefile.JSON(filepath.Join(root, "owner.json"), sourceProfileOwner{1, "fpl-core", "go", "synthetic-identity-instance", true}); err != nil {
		t.Fatal(err)
	}
	src, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(src, 0700)
	path := filepath.Join(src, "service.db")
	db, err := sqlite.Create(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Apply(ctx, db, "identity", identity.SourceMigrations()); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("PRAGMA table_info(users)")
	if err != nil {
		t.Fatal(err)
	}
	columns := []string{}
	values := []any{}
	for rows.Next() {
		var pos, required, primary int
		var name, kind string
		var def any
		if err := rows.Scan(&pos, &name, &kind, &required, &def, &primary); err != nil {
			t.Fatal(err)
		}
		var value any = "synthetic"
		if required == 0 {
			value = nil
		}
		if kind == "INTEGER" || kind == "BOOLEAN" {
			value = int64(0)
		}
		if kind == "DATETIME" {
			value = "2026-01-02 03:04:05"
		}
		switch name {
		case "id":
			value = sourceProfileAccount
		case "username", "username_normalized":
			value = "synthetic"
		case "email", "email_normalized":
			value = "synthetic@example.invalid"
		case "status":
			value = "active"
		case "platform_role":
			value = "user"
		case "avatar_relative_path", "avatar_content_type", "avatar_content_sha256":
			value = ""
		}
		columns = append(columns, `"`+name+`"`)
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if _, err := db.Exec(`INSERT INTO users (`+strings.Join(columns, ",")+`) VALUES(`+strings.TrimSuffix(strings.Repeat("?,", len(values)), ",")+`)`, values...); err != nil {
		t.Fatal(err)
	}
	db.Close()
	os.Chmod(path, 0400)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	identityRoot := filepath.Join(root, "identity")
	if err := os.Mkdir(identityRoot, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := identity.Initialize(ctx, identityRoot)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ids.ImportSourceSnapshot(ctx, path, digest, func(ctx context.Context, a identity.Account) error { return m.PrepareMigration(ctx, a, digest) })
	if err != nil {
		t.Fatal(err)
	}
	digests, err := ids.SourceImportDigests(ctx)
	if err != nil || len(digests) != 1 || digests[0] != digest {
		t.Fatal("real identity receipt missing", err)
	}
	ids.Close()
	lock.Close()
	p := sourceProfileOpen(t, root, sourceProfileAccount, digest)
	if err := p.WithStores(ctx, func(s *taskstore.Store, _ *secrets.Cipher, i *integrationstorage.Store) error {
		return errors.Join(s.RequireEmpty(ctx), i.RequireEmpty(ctx))
	}); err != nil {
		t.Fatal(err)
	}
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_pending")
}

func TestSourceProfileZeroAndDetectedBindingChangeNeverReadopt(t *testing.T) {
	ctx := context.Background()
	zero := &SourceImportProfile{}
	if !errors.Is(zero.CheckStaging(ctx), ErrSourceProfileInvalid) {
		t.Fatal("zero profile valid")
	}
	if err := zero.WithStores(ctx, func(*taskstore.Store, *secrets.Cipher, *integrationstorage.Store) error {
		t.Error("zero callback")
		return nil
	}); !errors.Is(err, ErrSourceProfileInvalid) {
		t.Fatal(err)
	}
	if err := zero.Close(); err != nil {
		t.Fatal(err)
	}
	root, id, digest := sourceProfileFixture(t)
	p := sourceProfileOpen(t, root, id, digest)
	marker := filepath.Join(root, ".storage-paused")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.CheckStaging(ctx), ErrSourceProfileInvalid) {
		t.Fatal("pause not detected")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.CheckStaging(ctx), ErrSourceProfileInvalid) {
		t.Fatal("invalidated handle readopted root")
	}
}
