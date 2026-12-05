package speechinstall

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"os"
	"path/filepath"
	"testing"
)

func TestActualShippedEngineFilesCopiedAgainstEmbeddedMetadata(t *testing.T) {
	s := store(t)
	op, e := s.Begin(context.Background(), request(), scope())
	if e != nil {
		t.Fatal(e)
	}
	defer op.Close()
	root, e := filepath.Abs("../../engines/local-speech")
	if e != nil {
		t.Fatal(e)
	}
	input, e := op.copyEngine(context.Background(), root, scope())
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	metadata, e := localspeech.EngineArtifacts()
	if e != nil || len(input.files) != len(metadata) {
		t.Fatal("incomplete shipped code proof")
	}
	for _, f := range metadata {
		b, e := op.root.ReadFile("engine/" + f.Relative)
		if e != nil || sha(b) != f.SHA256 {
			t.Fatal("code copy changed")
		}
	}
	if _, e = op.copyEngine(context.Background(), root, scope()); e == nil {
		t.Fatal("copied over owned code")
	}
}
func TestEngineCodeMutationAndLinksAreNotTrusted(t *testing.T) {
	for _, mode := range []string{"mutation", "link"} {
		t.Run(mode, func(t *testing.T) {
			s := store(t)
			op, e := s.Begin(context.Background(), request(), scope())
			if e != nil {
				t.Fatal(e)
			}
			defer op.Close()
			root := privateRoot(t)
			metadata, _ := localspeech.EngineArtifacts()
			source, _ := filepath.Abs("../../engines/local-speech")
			for _, f := range metadata {
				os.MkdirAll(filepath.Dir(filepath.Join(root, f.Relative)), 0700)
				b, e := os.ReadFile(filepath.Join(source, f.Relative))
				if e != nil {
					t.Fatal(e)
				}
				os.WriteFile(filepath.Join(root, f.Relative), b, 0600)
			}
			target := filepath.Join(root, "qwen/worker.py")
			if mode == "mutation" {
				os.WriteFile(target, []byte("changed"), 0600)
			} else {
				os.Rename(target, target+"-original")
				os.Symlink(target+"-original", target)
			}
			if _, e = op.copyEngine(context.Background(), root, scope()); e == nil {
				t.Fatal("altered shipped code accepted")
			}
		})
	}
}
