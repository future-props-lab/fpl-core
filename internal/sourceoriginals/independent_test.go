package sourceoriginals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type independentSourceFixture struct {
	body     []byte
	metadata protocol.SourceOriginal
	after    func()
}

func (f independentSourceFixture) Metadata(context.Context, string) (protocol.SourceOriginal, error) {
	return f.metadata, nil
}
func (f independentSourceFixture) Copy(ctx context.Context, m protocol.SourceOriginal, out io.Writer) error {
	_, e := out.Write(f.body)
	if f.after != nil {
		f.after()
	}
	return e
}
func independentFixture(t *testing.T) (string, publication.Provider, independentSourceFixture) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	body := []byte("Exact original historical bytes\n")
	h := sha256.Sum256(body)
	sha := hex.EncodeToString(h[:])
	m := protocol.SourceOriginal{Schema: 1, AssetID: "4915e96a-012b-4d8e-b01b-aa563915c72e", ApplicationID: "dsh-thought-workshop", Filename: "original.txt", MIME: "text/plain", ByteSize: int64(len(body)), SHA256: sha, ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
	p := publication.Provider{Version: 1, State: "verified_stopped", Application: m.ApplicationID, AccountID: "original-account", Source: originals.Source{ManifestSHA256: strings.Repeat("a", 64)}, Originals: []originals.Projection{{Owner: "original-account", Application: m.ApplicationID, AssetID: m.AssetID, ContentSHA256: sha, ByteSize: m.ByteSize, ManifestSHA256: strings.Repeat("a", 64)}}}
	return root, p, independentSourceFixture{body: body, metadata: m}
}
func TestIndependentOriginalRetainsExactBytesAndFreshScope(t *testing.T) {
	root, p, source := independentFixture(t)
	ctx := context.Background()
	current := true
	check := func(context.Context) error {
		if !current {
			return independentError()
		}
		return nil
	}
	providerSHA := strings.Repeat("b", 64)
	receipt, e := PreserveIndependent(ctx, root, p, providerSHA, source, check)
	if e != nil || receipt.Originals != 1 {
		t.Fatal(receipt, e)
	}
	service, e := OpenIndependent(ctx, root, receipt.IndexSHA256, p.AccountID, p.Application, providerSHA, check)
	if e != nil {
		t.Fatal(e)
	}
	scope := Scope{AccountID: p.AccountID, Application: p.Application, Authorize: check}
	read, e := service.Open(ctx, scope, source.metadata.AssetID)
	if e != nil {
		t.Fatal(e)
	}
	defer read.File.Close()
	bytes, e := io.ReadAll(read.File)
	if e != nil || string(bytes) != string(source.body) {
		t.Fatal(e)
	}
	foreign := scope
	foreign.AccountID = "foreign"
	if _, e = service.Open(ctx, foreign, source.metadata.AssetID); e == nil {
		t.Fatal("foreign account accepted")
	}
	foreign = scope
	foreign.Application = "dsh-video-editor"
	if _, e = service.Open(ctx, foreign, source.metadata.AssetID); e == nil {
		t.Fatal("foreign application accepted")
	}
	current = false
	if e = read.Revalidate(ctx); e == nil {
		t.Fatal("late revocation ignored")
	}
	current = true
	if e = os.WriteFile(filepath.Join(root, "bytes", source.metadata.SHA256), []byte(strings.Repeat("x", len(source.body))), 0600); e != nil {
		t.Fatal(e)
	}
	if e = read.Revalidate(ctx); e == nil {
		t.Fatal("changed bytes accepted")
	}
	if _, e = service.Open(ctx, scope, source.metadata.AssetID); e == nil {
		t.Fatal("corrupt original served")
	}
}
func TestIndependentCopyNeverPublishesCorruptOrRevokedSource(t *testing.T) {
	for _, mode := range []string{"corrupt", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			root, p, source := independentFixture(t)
			current := true
			check := func(context.Context) error {
				if !current {
					return independentError()
				}
				return nil
			}
			if mode == "corrupt" {
				source.body = []byte(strings.Repeat("x", len(source.body)))
			} else {
				source.after = func() { current = false }
			}
			if _, e := PreserveIndependent(context.Background(), root, p, strings.Repeat("c", 64), source, check); e == nil {
				t.Fatal("unconfirmed original published")
			}
			if _, e := os.Stat(filepath.Join(root, "index.json")); !os.IsNotExist(e) {
				t.Fatal("unconfirmed index published")
			}
		})
	}
}
