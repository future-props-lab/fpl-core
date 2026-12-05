package speechinstall

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/google/uuid"
)

func privateRoot(t *testing.T) string {
	t.Helper()
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0700); e != nil {
		t.Fatal(e)
	}
	return p
}
func scope() Scope {
	return Scope{Check: func(context.Context) error { return nil }, Observe: func(Observation) error { return nil }}
}
func request() Request {
	return Request{TaskID: uuid.NewString(), RequestID: uuid.NewString(), ModelID: localspeech.QwenSmall, Action: "install", ExpectedConfigRevision: 3}
}
func store(t *testing.T) *Store {
	t.Helper()
	s, e := Initialize(filepath.Join(privateRoot(t), "installer"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func fixture(t *testing.T, raw []byte) (*Store, *Operation, *Bundle) {
	t.Helper()
	s := store(t)
	c, e := localspeech.MaintenanceContract(localspeech.QwenSmall, "install")
	if e != nil {
		t.Fatal(e)
	}
	c.PythonArchive = localspeech.Artifact{URL: "https://fixture.invalid/python.tar.gz", Size: int64(len(raw)), SHA256: sha(raw)}
	c.UVArchive = c.PythonArchive
	c.Definition.Weights = []localspeech.Artifact{{URL: "https://fixture.invalid/weights", Path: "model.safetensors", Size: int64(len(raw)), SHA256: sha(raw)}}
	// Private test-only manifest substitution never exists on the public API.
	s.contractFor = func(string, string) (localspeech.InstallContract, error) { return c, nil }
	op, e := s.begin(context.Background(), request(), scope(), c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { op.Close() })
	root := privateRoot(t)
	if e = os.WriteFile(filepath.Join(root, sha(raw)), raw, 0600); e != nil {
		t.Fatal(e)
	}
	bundle, e := OpenBundle(root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { bundle.Close() })
	return s, op, bundle
}
func staged(t *testing.T, op *Operation, b *Bundle) *VerifiedArtifact {
	t.Helper()
	a, e := op.StageArtifact(context.Background(), "python", b, scope())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

type member struct {
	name       string
	kind       byte
	data, link string
	mode       int64
	size       int64
}

func archive(t *testing.T, items ...member) []byte {
	t.Helper()
	var out bytes.Buffer
	g := gzip.NewWriter(&out)
	w := tar.NewWriter(g)
	for _, v := range items {
		kind := v.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		mode := v.mode
		if mode == 0 {
			mode = 0644
		}
		size := int64(len(v.data))
		if v.size != 0 {
			size = v.size
		}
		h := &tar.Header{Name: v.name, Typeflag: kind, Mode: mode, Size: size, Linkname: v.link}
		if e := w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if v.data != "" {
			if _, e := w.Write([]byte(v.data)); e != nil {
				t.Fatal(e)
			}
		}
	}
	_ = w.Close()
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}

func TestInitializationAndIntentSurviveRestartWithoutAuthority(t *testing.T) {
	ctx := context.Background()
	parent := privateRoot(t)
	path := filepath.Join(parent, "new")
	if _, e := Open(path); e == nil {
		t.Fatal("Open initialized")
	}
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := Initialize(path); e == nil {
		t.Fatal("adopted existing empty root")
	}
	s := store(t)
	r := request()
	op, e := s.Begin(ctx, r, scope())
	if e != nil {
		t.Fatal(e)
	}
	defer op.Close()
	if e = s.CheckGate(ctx); e == nil {
		t.Fatal("live intent did not gate")
	}
	if _, e = s.Begin(ctx, r, scope()); e == nil {
		t.Fatal("duplicate got live authority")
	}
	if _, e = s.Begin(ctx, request(), scope()); e == nil {
		t.Fatal("different request bypassed intent")
	}
	root := s.path
	s.Close()
	reopened, e := Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	summary, e := reopened.Inspect(ctx)
	if e != nil || !summary.Pending || summary.Phase != "started" {
		t.Fatal("pending intent lost")
	}
	if _, e = reopened.Begin(ctx, r, scope()); e == nil {
		t.Fatal("restart minted live operation")
	}
	if e = op.check(); e == nil {
		t.Fatal("closed store left old capability valid")
	}
}
func TestBeginAuthorizationAndLostObservation(t *testing.T) {
	for _, mode := range []string{"denied", "cancelled", "lost-observer"} {
		t.Run(mode, func(t *testing.T) {
			s := store(t)
			sc := scope()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "denied" {
				sc.Check = func(context.Context) error { return errors.New("no") }
			}
			if mode == "cancelled" {
				cancel()
			}
			if mode == "lost-observer" {
				sc.Observe = func(Observation) error { return errors.New("lost ack") }
			}
			if op, e := s.Begin(ctx, request(), sc); e == nil || op != nil {
				t.Fatal("unexpected live permit")
			}
			summary, e := s.Inspect(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			if summary.Pending != (mode == "lost-observer") {
				t.Fatal("wrong crash gate")
			}
			if mode == "lost-observer" {
				entries, _ := os.ReadDir(s.path)
				if len(entries) != 2 {
					t.Fatal("continued after lost observe")
				}
			}
		})
	}
}
func TestConcurrentBeginHasOneWinner(t *testing.T) {
	s := store(t)
	other, e := Open(s.path)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	var wg sync.WaitGroup
	var winners atomic.Int32
	for _, candidate := range []*Store{s, other} {
		wg.Go(func() {
			op, e := candidate.Begin(context.Background(), request(), scope())
			if e == nil {
				winners.Add(1)
				op.Close()
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("winners=%d", winners.Load())
	}
}
func TestCorruptIntentAndUnknownFilesFailClosed(t *testing.T) {
	for _, mode := range []string{"unknown", "json", "contract", "request", "marker"} {
		t.Run(mode, func(t *testing.T) {
			s := store(t)
			if mode == "unknown" {
				os.WriteFile(filepath.Join(s.path, "unknown"), []byte("keep"), 0600)
			} else {
				op, e := s.Begin(context.Background(), request(), scope())
				if e != nil {
					t.Fatal(e)
				}
				op.Close()
				name := intentName
				raw, _ := os.ReadFile(filepath.Join(s.path, name))
				var v map[string]any
				json.Unmarshal(raw, &v)
				switch mode {
				case "json":
					raw = []byte(`{`)
				case "contract":
					v["contract_sha256"] = strings.Repeat("a", 64)
					raw, _ = json.Marshal(v)
				case "request":
					v["request_sha256"] = strings.Repeat("a", 64)
					raw, _ = json.Marshal(v)
				case "marker":
					name = markerName
					raw = []byte(`{}`)
				}
				os.WriteFile(filepath.Join(s.path, name), raw, 0600)
			}
			if e := s.CheckGate(context.Background()); e == nil {
				t.Fatal("corruption cleared gate")
			}
		})
	}
}
func TestRootReplacementAndReentrantCloseNeverRedirect(t *testing.T) {
	t.Run("replace", func(t *testing.T) {
		s := store(t)
		original := s.path + "-retained"
		if e := os.Rename(s.path, original); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(s.path, 0700); e != nil {
			t.Fatal(e)
		}
		os.WriteFile(filepath.Join(s.path, "canary"), []byte("keep"), 0600)
		if _, e := s.Begin(context.Background(), request(), scope()); e == nil {
			t.Fatal("swapped root adopted")
		}
		s.Close()
		b, _ := os.ReadFile(filepath.Join(s.path, "canary"))
		if string(b) != "keep" {
			t.Fatal("foreign replacement changed")
		}
	})
	t.Run("close-callback", func(t *testing.T) {
		s := store(t)
		sc := scope()
		sc.Check = func(context.Context) error { return s.Close() }
		if _, e := s.Begin(context.Background(), request(), sc); e == nil {
			t.Fatal("closed store writable")
		}
	})
}

func TestArtifactBoundFDHashAndPrivateReceipt(t *testing.T) {
	raw := bytes.Repeat([]byte("artifact"), 100000)
	s, op, b := fixture(t, raw)
	a := staged(t, op, b)
	if a.record.Artifact.SHA256 != sha(raw) || a.info.Mode().Perm() != 0600 {
		t.Fatal("wrong evidence")
	}
	if _, e := json.Marshal(a); e == nil {
		t.Fatal("capability serialized")
	}
	if _, e := op.StageArtifact(context.Background(), "python", b, scope()); e == nil {
		t.Fatal("adopted/replaced staged artifact")
	}
	if e := s.CheckGate(context.Background()); e == nil {
		t.Fatal("artifact falsely completed install")
	}
	a.Close()
	if e := a.check(); e == nil {
		t.Fatal("closed cap usable")
	}
}

type openFunc func(context.Context, localspeech.Artifact) (*os.File, error)

func (f openFunc) Open(ctx context.Context, a localspeech.Artifact) (*os.File, error) {
	return f(ctx, a)
}
func TestArtifactsRejectMissingLinksDigestMutationAndForeignRole(t *testing.T) {
	for _, mode := range []string{"missing", "symlink", "sha", "mutation", "role", "bundle-swap"} {
		t.Run(mode, func(t *testing.T) {
			raw := bytes.Repeat([]byte("x"), 1<<20)
			_, op, b := fixture(t, raw)
			source := ArtifactSource(b)
			sc := scope()
			role := "python"
			named := filepath.Join(b.path, sha(raw))
			switch mode {
			case "missing":
				os.Remove(named)
			case "symlink":
				os.Rename(named, named+"-real")
				os.Symlink(named+"-real", named)
			case "sha":
				os.WriteFile(named, bytes.Repeat([]byte("y"), len(raw)), 0600)
			case "mutation":
				opened := false
				sc.Check = func(context.Context) error {
					if opened {
						opened = false
						os.WriteFile(named, bytes.Repeat([]byte("z"), len(raw)), 0600)
					}
					return nil
				}
				source = openFunc(func(ctx context.Context, a localspeech.Artifact) (*os.File, error) {
					f, e := b.Open(ctx, a)
					opened = true
					return f, e
				})
			case "role":
				role = "weight:../../foreign"
			case "bundle-swap":
				os.Rename(b.path, b.path+"-retained")
				os.Mkdir(b.path, 0700)
				os.WriteFile(named, raw, 0600)
			}
			if a, e := op.StageArtifact(context.Background(), role, source, sc); e == nil {
				a.Close()
				t.Fatal("invalid artifact accepted")
			}
			if content, e := os.ReadFile(named); e == nil && mode == "bundle-swap" && !bytes.Equal(content, raw) {
				t.Fatal("replacement modified")
			}
		})
	}
}
func TestArtifactLateObservationAndCancellationKeepFiles(t *testing.T) {
	t.Run("late", func(t *testing.T) {
		_, op, b := fixture(t, []byte("whole"))
		sc := scope()
		sc.Observe = func(Observation) error { return errors.New("lost") }
		a, e := op.StageArtifact(context.Background(), "python", b, sc)
		if e == nil || a == nil {
			t.Fatal("positive fact lost")
		}
		defer a.Close()
		if e = a.check(); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("partial", func(t *testing.T) {
		_, op, b := fixture(t, bytes.Repeat([]byte("x"), 2<<20))
		sc := scope()
		var checks int
		sc.Check = func(context.Context) error {
			checks++
			if checks > 5 {
				return errors.New("revoked")
			}
			return nil
		}
		a, e := op.StageArtifact(context.Background(), "python", b, sc)
		if e == nil || a != nil {
			t.Fatal("cancel accepted")
		}
		info, e := op.root.Stat("artifact-" + sha([]byte("python")))
		if e != nil || info.Size() == 0 || info.Size() >= 2<<20 {
			t.Fatal("partial not retained")
		}
		if _, e = op.StageArtifact(context.Background(), "python", b, scope()); e == nil {
			t.Fatal("partial overwritten")
		}
	})
}

func TestTarOfficialStyleInternalLinksAndFullInventory(t *testing.T) {
	raw := archive(t, member{name: "python", kind: tar.TypeDir}, member{name: "python/bin/python3.12", data: "executable", mode: 0755}, member{name: "python/bin/python3", kind: tar.TypeSymlink, link: "python3.12"}, member{name: "python/lib/中文.txt", data: "library"}, member{name: "python/lib/copy", kind: tar.TypeLink, link: "python/lib/中文.txt"}, member{name: "python/bin/lib", kind: tar.TypeSymlink, link: "../lib"})
	s, op, b := fixture(t, raw)
	a := staged(t, op, b)
	summary, e := op.ExtractTar(context.Background(), a, scope())
	if e != nil {
		t.Fatal(e)
	}
	if summary.Entries != 6 || summary.Bytes != 17 || !validSHA(summary.InventorySHA256) {
		t.Fatal("incomplete summary")
	}
	root, e := op.root.OpenRoot("extracted-python")
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	file, e := root.Open("python/bin/python3")
	if e != nil {
		t.Fatal(e)
	}
	content, _ := io.ReadAll(file)
	file.Close()
	if string(content) != "executable" {
		t.Fatal("venv-style link broken")
	}
	original, _ := root.Stat("python/lib/中文.txt")
	copy, _ := root.Stat("python/lib/copy")
	if !os.SameFile(original, copy) {
		t.Fatal("hardlink not preserved")
	}
	if _, e = op.ExtractTar(context.Background(), a, scope()); e == nil {
		t.Fatal("adopted existing extraction")
	}
	if e := s.CheckGate(context.Background()); e == nil {
		t.Fatal("extract cleared installation gate")
	}
}
func TestTarRejectsEscapesAliasesSpecialAndTruncated(t *testing.T) {
	cases := map[string][]member{
		"absolute": {{name: "/escape", data: "x"}}, "traversal": {{name: "../escape", data: "x"}}, "duplicate": {{name: "file", data: "x"}, {name: "file", data: "y"}}, "alias": {{name: "A/x", data: "x"}, {name: "a/y", data: "y"}},
		"symlink-escape": {{name: "link", kind: tar.TypeSymlink, link: "../escape"}}, "hardlink-escape": {{name: "link", kind: tar.TypeLink, link: "../escape"}}, "link-parent": {{name: "dir", kind: tar.TypeSymlink, link: "safe"}, {name: "dir/file", data: "x"}}, "cycle": {{name: "a", kind: tar.TypeSymlink, link: "b"}, {name: "b", kind: tar.TypeSymlink, link: "a"}},
		"lexical-link-escape": {{name: "deep/a", kind: tar.TypeSymlink, link: ".."}, {name: "b", kind: tar.TypeSymlink, link: "deep/a/../outside"}}, "device": {{name: "dev", kind: tar.TypeChar}}, "too-large": {{name: "large", size: maxExpandedBytes + 1}}, "truncated": {{name: "file", data: "content"}}, "empty": {}}
	for name, items := range cases {
		t.Run(name, func(t *testing.T) {
			raw := archive(t, items...)
			if name == "truncated" {
				raw = raw[:len(raw)-7]
			}
			_, op, b := fixture(t, raw)
			a := staged(t, op, b)
			if _, e := op.ExtractTar(context.Background(), a, scope()); e == nil {
				t.Fatal("unsafe archive accepted")
			}
			if _, e := op.root.Stat("extracted-python"); !os.IsNotExist(e) {
				t.Fatal("invalid inventory started extraction")
			}
		})
	}
}
func TestExtractionPartialUnknownAndLateObserveNeverBecomeReady(t *testing.T) {
	for _, mode := range []string{"partial", "unknown", "artifact-swap", "late"} {
		t.Run(mode, func(t *testing.T) {
			_, op, b := fixture(t, archive(t, member{name: "bin/python", data: strings.Repeat("x", 1<<20), mode: 0755}))
			a := staged(t, op, b)
			sc := scope()
			changed := false
			sc.Check = func(context.Context) error {
				_, e := op.root.Stat("extracted-python/bin/python")
				if e == nil && !changed {
					changed = true
					switch mode {
					case "partial":
						return errors.New("revoked")
					case "unknown":
						root, _ := op.root.OpenRoot("extracted-python")
						defer root.Close()
						exclusive(root, "unknown", []byte("keep"))
					case "artifact-swap":
						op.root.Rename(a.record.Token, a.record.Token+"-retained")
						exclusive(op.root, a.record.Token, []byte("other"))
					}
				}
				if mode == "partial" && changed {
					return errors.New("revoked")
				}
				return nil
			}
			if mode == "late" {
				sc.Observe = func(Observation) error { return errors.New("lost ack") }
			}
			summary, e := op.ExtractTar(context.Background(), a, sc)
			if e == nil {
				t.Fatal("unconfirmed extraction accepted")
			}
			if _, e := op.root.Stat("extracted-python"); e != nil {
				t.Fatal("partial removed")
			}
			_, receiptErr := op.root.Stat("extracted-python.json")
			if mode == "late" {
				if receiptErr != nil || !validSHA(summary.InventorySHA256) {
					t.Fatal("complete fact lost")
				}
			} else if receiptErr == nil {
				t.Fatal("partial has complete receipt")
			}
		})
	}
}

func TestTarBoundedInventoryChecksumAndNormalizedAlias(t *testing.T) {
	for _, kind := range []string{"entries", "crc", "unicode-alias", "hardlink-missing", "trailing"} {
		t.Run(kind, func(t *testing.T) {
			var raw []byte
			switch kind {
			case "entries":
				items := make([]member, maxTarEntries+1)
				for i := range items {
					items[i] = member{name: fmt.Sprintf("d%d", i), kind: tar.TypeDir}
				}
				raw = archive(t, items...)
			case "crc":
				raw = archive(t, member{name: "file", data: "x"})
				raw[len(raw)-8] ^= 1
			case "unicode-alias":
				raw = archive(t, member{name: "é/x", data: "x"}, member{name: "e\u0301/y", data: "y"})
			case "hardlink-missing":
				raw = archive(t, member{name: "alias", kind: tar.TypeLink, link: "missing"})
			case "trailing":
				base := archive(t, member{name: "file", data: "x"})
				g, e := gzip.NewReader(bytes.NewReader(base))
				if e != nil {
					t.Fatal(e)
				}
				plain, _ := io.ReadAll(g)
				g.Close()
				var out bytes.Buffer
				writer := gzip.NewWriter(&out)
				writer.Write(append(plain, []byte("unexpected")...))
				writer.Close()
				raw = out.Bytes()
			}
			_, op, b := fixture(t, raw)
			a := staged(t, op, b)
			if _, e := op.ExtractTar(context.Background(), a, scope()); e == nil {
				t.Fatal("archive policy bypassed")
			}
			if _, e := op.root.Stat("extracted-python"); !os.IsNotExist(e) {
				t.Fatal("unvalidated inventory extracted")
			}
		})
	}
}
func TestMaintenanceActionDoesNotAuthorizeUnrelatedArtifacts(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			s := store(t)
			r := request()
			r.Action = action
			op, e := s.Begin(context.Background(), r, scope())
			if e != nil {
				t.Fatal(e)
			}
			defer op.Close()
			var opens int
			source := openFunc(func(context.Context, localspeech.Artifact) (*os.File, error) {
				opens++
				return nil, errors.New("unexpected")
			})
			role := "weight:config.json"
			if action == "uninstall" {
				role = "python"
			}
			if _, e := op.StageArtifact(context.Background(), role, source, scope()); e == nil || opens != 0 {
				t.Fatal("repair/uninstall fetched forbidden artifact")
			}
		})
	}
}
func TestZeroAndClosedCapabilitiesCannotStartWork(t *testing.T) {
	ctx := context.Background()
	s := new(Store)
	if s.CheckGate(ctx) == nil {
		t.Fatal("zero store ready")
	}
	s.Close()
	op := new(Operation)
	if _, e := op.StageArtifact(ctx, "python", openFunc(func(context.Context, localspeech.Artifact) (*os.File, error) { t.Fatal("opened"); return nil, nil }), scope()); e == nil {
		t.Fatal("zero operation live")
	}
	op.Close()
	a := new(VerifiedArtifact)
	if a.check() == nil {
		t.Fatal("zero artifact valid")
	}
	a.Close()
	b := new(Bundle)
	if _, e := b.Open(ctx, localspeech.Artifact{}); e == nil {
		t.Fatal("zero bundle valid")
	}
	b.Close()
}
