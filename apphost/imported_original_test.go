package apphost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/fpl-core/client"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

type importedCore struct {
	body    []byte
	session string
	calls   int
	after   func()
	failure error
}

func (*importedCore) ApplicationID() string { return "dsh-thought-workshop" }
func (s *importedCore) CopySourceOriginal(_ context.Context, session string, _ protocol.SourceOriginal, _ int64, dst io.Writer) error {
	s.calls++
	s.session = session
	if _, err := dst.Write(s.body); err != nil {
		return err
	}
	if s.after != nil {
		s.after()
	}
	return s.failure
}
func importedFixture(t *testing.T) (ImportedOriginalReader, context.Context, assets.Asset, *importedCore, *testAuthority) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("original 中文\n"), 100000)
	sum := sha256.Sum256(body)
	a := assets.Asset{ID: "33333333-3333-4333-8333-333333333333", OwnerID: "canonical-id", OriginalFilename: "旧素材.txt", DisplayName: "旧素材", MIMEType: "text/plain", ByteSize: int64(len(body)), StorageVersion: assets.ImportedStorageVersion, StorageKey: "opaque-import-binding", Revision: 7}
	binding := ImportedOriginalReference{Asset: a, Original: protocol.SourceOriginal{Schema: 1, AssetID: a.ID, ApplicationID: "dsh-thought-workshop", Filename: a.OriginalFilename, MIME: a.MIMEType, ByteSize: a.ByteSize, SHA256: hex.EncodeToString(sum[:]), ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}}
	core := &importedCore{body: body}
	authority := &testAuthority{}
	session, err := authority.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Account: session.Account, OwnerID: a.OwnerID, Token: "synthetic-token", Actor: protocol.Actor{AuthKind: "session", SessionID: &session.ID}, authority: authority}
	ctx := context.WithValue(context.Background(), principalKey{}, p)
	reader := ImportedOriginalReader{Core: core, TempRoot: root, MaxBytes: a.ByteSize, Binding: func(_ context.Context, owner, id string) (ImportedOriginalReference, error) {
		if owner != a.OwnerID || id != a.ID {
			return ImportedOriginalReference{}, errors.New("wrong provider scope")
		}
		return binding, nil
	}}
	return reader, ctx, a, core, authority
}
func assertNoImportedCache(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary original persisted", err, len(entries))
	}
}

func TestImportedOriginalReaderPreservesSessionAndReturnsOnlyVerifiedPrivateFD(t *testing.T) {
	r, ctx, a, core, _ := importedFixture(t)
	f, err := r.OpenImported(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	assertNoImportedCache(t, r.TempRoot)
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0600 || info.Size() != a.ByteSize {
		t.Fatal("private exact FD required", err)
	}
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, core.body) || core.calls != 1 || core.session != "synthetic-token" {
		t.Fatal("source bytes/session changed", err)
	}
	if _, err = r.OpenImported(context.Background(), a); err == nil {
		t.Fatal("anonymous context borrowed source session")
	}
	other := a
	other.OwnerID = "other-owner"
	if _, err = r.OpenImported(ctx, other); err == nil {
		t.Fatal("owner override accepted")
	}
	if core.calls != 1 {
		t.Fatal("unauthorized request reached Core")
	}
}

func TestImportedOriginalReaderRejectsDriftAndUnknownTransfersWithoutRetry(t *testing.T) {
	for _, name := range []string{"bad hash", "short", "overlong", "unknown transfer", "late revoke", "late binding", "late cancel", "unbound", "unsupported storage"} {
		t.Run(name, func(t *testing.T) {
			r, ctx, a, core, authority := importedFixture(t)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			sentinel := errors.New("synthetic unknown transfer")
			switch name {
			case "bad hash":
				core.body = bytes.Repeat([]byte("x"), len(core.body))
			case "short":
				core.body = core.body[:len(core.body)-1]
			case "overlong":
				core.body = append(core.body, 0)
			case "unknown transfer":
				core.failure = sentinel
			case "late revoke":
				core.after = func() { authority.revoked = true }
			case "late cancel":
				core.after = cancel
			case "unbound":
				r.Binding = nil
			case "unsupported storage":
				a.StorageVersion = 2
			}
			// Value receivers retain the binding function captured at assembly.
			// Model provider drift through the function's backing fact instead.
			if name == "late binding" {
				old := r.Binding
				changed := false
				r.Binding = func(ctx context.Context, owner, id string) (ImportedOriginalReference, error) {
					v, e := old(ctx, owner, id)
					if changed {
						v.Original.SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
					}
					return v, e
				}
				core.after = func() { changed = true }
			}
			f, err := r.OpenImported(ctx, a)
			if err == nil || f != nil {
				if f != nil {
					f.Close()
				}
				t.Fatal("unconfirmed original escaped")
			}
			if name == "unknown transfer" && !errors.Is(err, sentinel) {
				t.Fatal("unknown outcome lost", err)
			}
			if name == "late cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost", err)
			}
			if core.calls > 1 {
				t.Fatal("transfer replayed")
			}
			assertNoImportedCache(t, r.TempRoot)
		})
	}
}

func TestImportedOriginalReaderPublicSDKAndOwnedSQLStore(t *testing.T) {
	r, ctx, _, fake, _ := importedFixture(t)
	dbRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dbRoot, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(dbRoot, "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = sqlite.Apply(ctx, db, "assets", assets.Migrations()); err != nil {
		t.Fatal(err)
	}
	store, err := assets.New(ctx, db, dbRoot)
	if err != nil {
		t.Fatal(err)
	}
	upload, err := store.UploadLibrary(ctx, "canonical-id", assets.Upload{RequestID: "synthetic-import-baseline", Filename: "旧素材.txt", MIME: "text/plain", Data: fake.body, MaxBytes: int64(len(fake.body))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE visual_assets SET storage_version=3 WHERE id=?", upload.ID); err != nil {
		t.Fatal(err)
	}
	a, err := store.Describe(ctx, "canonical-id", upload.ID)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(fake.body)
	original := protocol.SourceOriginal{Schema: 1, AssetID: a.ID, ApplicationID: "dsh-thought-workshop", Filename: a.OriginalFilename, MIME: a.MIMEType, ByteSize: a.ByteSize, SHA256: hex.EncodeToString(sum[:]), ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
	var metadataReads, contentReads atomic.Int32
	serviceSecret := strings.Repeat("s", 48)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Authorization") != "Bearer "+serviceSecret || q.Header.Get("X-FPL-User-Session") != "synthetic-token" {
			t.Error("original identity not forwarded")
			http.Error(w, "denied", 403)
			return
		}
		base := "/v1/applications/dsh-thought-workshop/source-originals/" + a.ID
		switch q.URL.Path {
		case base:
			metadataReads.Add(1)
			json.NewEncoder(w).Encode(original)
		case base + "/content":
			contentReads.Add(1)
			w.Header().Set("Content-Type", original.MIME)
			w.Header().Set("Content-Length", strconv.FormatInt(original.ByteSize, 10))
			w.Header().Set("X-FPL-Original-SHA256", original.SHA256)
			w.Header().Set("X-FPL-Original-Asset", a.ID)
			w.Header().Set("X-FPL-Original-Application", original.ApplicationID)
			w.Write(fake.body)
		default:
			http.NotFound(w, q)
		}
	}))
	defer srv.Close()
	sdk, err := client.New(srv.URL, "dsh-thought-workshop", serviceSecret)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	r.Core = sdk
	r.Binding = func(_ context.Context, owner, id string) (ImportedOriginalReference, error) {
		if owner != a.OwnerID || id != a.ID {
			return ImportedOriginalReference{}, errors.New("wrong binding")
		}
		return ImportedOriginalReference{Asset: a, Original: original}, nil
	}
	store, err = store.WithImportedOriginals(r)
	if err != nil {
		t.Fatal(err)
	}
	f, actual, err := store.Content(ctx, a.OwnerID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || actual != a || !bytes.Equal(got, fake.body) {
		t.Fatal("owned Assets + SDK bytes", err)
	}
	if contentReads.Load() != 1 || metadataReads.Load() != 2 {
		t.Fatal("unexpected replay", contentReads.Load(), metadataReads.Load())
	}
	assertNoImportedCache(t, r.TempRoot)
	if _, err = db.ExecContext(ctx, "UPDATE visual_assets SET revision=revision+1 WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	if f, _, err = store.Content(ctx, a.OwnerID, a.ID); err == nil || f != nil {
		t.Fatal("changed local import row accepted")
	}
	if contentReads.Load() != 1 {
		t.Fatal("changed binding reread original")
	}
}
