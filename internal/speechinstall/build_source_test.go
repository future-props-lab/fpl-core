package speechinstall

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

func TestBuildSourceIndependentAndFrozen(t *testing.T) {
	op, options, source := prepareFixture(t, localspeech.Zonos)
	p, e := op.Prepare(context.Background(), options, source, scope())
	if e != nil {
		t.Fatal(e)
	}
	for _, pkg := range op.contract.OfficialSourcePackages {
		original, e := os.ReadFile(filepath.Join(op.absolute(), "extracted-source", "source", pkg, "pyproject.toml"))
		if e != nil || string(original) != "[project]\n" {
			t.Fatal("original adopted build mutation", e)
		}
		derived, e := os.ReadFile(filepath.Join(op.absolute(), "build-source", "source", pkg, "build", "generated.py"))
		if e != nil || string(derived) != "synthetic derived code" {
			t.Fatal("derived output absent", e)
		}
	}
	if _, e = p.Proof(context.Background(), scope()); e != nil {
		t.Fatal(e)
	}
	// The new copy is tracked in the actual frozen inventory, including restart.
	if _, e = readPrepared(context.Background(), op, sha(p.raw), scope()); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(op.absolute(), "build-source", "unknown.py"), []byte("unknown"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = p.Proof(context.Background(), scope()); e == nil {
		t.Fatal("post-build unknown accepted")
	}
}

func TestBuildSourceRejectsOriginalAndEscapeMutation(t *testing.T) {
	for _, mode := range []string{"original", "escape", "archive", "before-build", "replaced-root"} {
		t.Run(mode, func(t *testing.T) {
			op, options, source := prepareFixture(t, localspeech.Zonos)
			sc := scope()
			sc.Observe = func(ob Observation) error {
				if ob.Phase == "command_issued:official_packages" {
					if mode == "replaced-root" {
						if e := os.Rename(filepath.Join(op.absolute(), "build-source"), filepath.Join(op.absolute(), "displaced-build-source")); e != nil {
							return e
						}
						return os.Mkdir(filepath.Join(op.absolute(), "build-source"), 0700)
					}
					if mode == "archive" {
						return os.WriteFile(filepath.Join(op.absolute(), "artifact-"+sha([]byte("source"))), []byte("changed"), 0600)
					}
					if mode != "before-build" {
						return os.WriteFile(filepath.Join(op.absolute(), "maintenance-home", "build-test-mode"), []byte(mode), 0600)
					}
				}
				if mode == "before-build" && ob.Phase == "command_confirmed:dependencies" {
					return os.WriteFile(filepath.Join(op.absolute(), "build-source", "unissued.py"), []byte("unexpected"), 0600)
				}
				return nil
			}
			if p, e := op.Prepare(context.Background(), options, source, sc); e == nil || p != nil {
				t.Fatal("untrusted mutation published")
			}
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("mutation released gate")
			}
			if _, e := os.Stat(filepath.Join(op.absolute(), "prepared.json")); !os.IsNotExist(e) {
				t.Fatal("mutation acquired prepared receipt")
			}
		})
	}
}

func TestBuildSourceCopyRejectsForgedExtractionAndNoOverwrite(t *testing.T) {
	for _, mode := range []string{"receipt", "original", "existing"} {
		t.Run(mode, func(t *testing.T) {
			op, _, source := prepareFixture(t, localspeech.Zonos)
			a, e := op.StageArtifact(context.Background(), "source", source, scope())
			if e != nil {
				t.Fatal(e)
			}
			defer a.Close()
			if _, e = op.ExtractTar(context.Background(), a, scope()); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "receipt":
				raw, e := os.ReadFile(filepath.Join(op.absolute(), "extracted-source.json"))
				if e != nil {
					t.Fatal(e)
				}
				var r extractionRecord
				if json.Unmarshal(raw, &r) != nil {
					t.Fatal("fixture")
				}
				r.Inventory[0].Name = "forged"
				raw, _ = json.Marshal(r)
				if os.WriteFile(filepath.Join(op.absolute(), "extracted-source.json"), raw, 0600) != nil {
					t.Fatal("fixture")
				}
			case "original":
				if os.WriteFile(filepath.Join(op.absolute(), "extracted-source", "source", "model", "pyproject.toml"), []byte("changed"), 0600) != nil {
					t.Fatal("fixture")
				}
			case "existing":
				if os.Mkdir(filepath.Join(op.absolute(), "build-source"), 0700) != nil {
					t.Fatal("fixture")
				}
			}
			if _, e = op.copyBuildSource(context.Background(), a, scope()); e == nil {
				t.Fatal("copy trusted invalid source")
			}
		})
	}
}

func TestLegacyPreparedNamesDoNotAdoptBuildTree(t *testing.T) {
	// This is a manifest-layer compatibility test, not a fabricated installation.
	op, _, _ := prepareFixture(t, localspeech.Zonos)
	legacy := preparedRecord{Inventory: fileInventory{Entries: []installedFile{{Path: "extracted-source", Kind: "directory"}}}}
	if e := op.checkPreparedNames(legacy); e != nil {
		t.Fatal(e)
	}
	paths := generationPaths(legacy)
	if strings.Contains(strings.Join(paths, ","), "build-source") {
		t.Fatal("legacy grew a new root")
	}
	if e := os.Mkdir(filepath.Join(op.absolute(), "build-source"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := op.checkPreparedNames(legacy); e == nil {
		t.Fatal("legacy adopted unknown build tree")
	}
	legacy.Inventory.Entries = append(legacy.Inventory.Entries, installedFile{Path: "build-source", Kind: "directory"})
	if e := op.checkPreparedNames(legacy); e != nil {
		t.Fatal(e)
	}
}
