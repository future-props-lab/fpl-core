package localspeech

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func privateRoot(t *testing.T) string {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	return root
}
func write(t *testing.T, path string, body []byte, mode os.FileMode) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, body, mode); e != nil {
		t.Fatal(e)
	}
}
func attestationFixture(t *testing.T) (RuntimeConfig, []byte, []byte) {
	t.Helper()
	engine, env, interp, weights := privateRoot(t), privateRoot(t), privateRoot(t), privateRoot(t)
	files := map[string][]byte{"qwen/worker.py": []byte("# synthetic\n"), "qwen/requirements.txt": []byte("synthetic==1\n")}
	var src sourceManifest
	for name, body := range files {
		write(t, filepath.Join(engine, name), body, 0600)
		var entry struct {
			Output string `json:"output"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		}
		entry.Output = name
		entry.Size = int64(len(body))
		entry.SHA256 = sha(body)
		src.Files = append(src.Files, entry)
	}
	executable := []byte("#!/bin/sh\nexit 0\n")
	write(t, filepath.Join(interp, "python"), executable, 0700)
	os.Mkdir(filepath.Join(env, "bin"), 0700)
	if e := os.Symlink(filepath.Join(interp, "python"), filepath.Join(env, "bin/python")); e != nil {
		t.Fatal(e)
	}
	data := []byte("synthetic weights")
	write(t, filepath.Join(weights, "model.bin"), data, 0600)
	m := manifest{Version: 1, MinimumMacOS: "15.0", Models: []modelDefinition{{ID: QwenSmall, Files: []Artifact{{Path: "model.bin", Size: int64(len(data)), SHA256: sha(data)}}}}}
	mr, _ := json.Marshal(m)
	sr, _ := json.Marshal(src)
	c := RuntimeConfig{EngineRoot: engine, EnvironmentRoot: env, InterpreterRoot: interp, Executable: filepath.Join(env, "bin/python"), ExecutableSHA256: sha(executable), ModelRoot: weights, ModelID: QwenSmall, VerifyEnvironment: func(context.Context, EnvironmentSpec) error { return nil }}
	return c, mr, sr
}
func TestAttestationRequiresActualPinnedFilesEnvironmentProofAndPlatform(t *testing.T) {
	for _, bad := range []string{"good", "missing-proof", "failed-proof", "platform", "bad-weight", "bad-worker", "bad-python", "host-python", "root-symlink", "cancelled"} {
		t.Run(bad, func(t *testing.T) {
			c, m, s := attestationFixture(t)
			platform := func() bool { return true }
			ctx := context.Background()
			calls := 0
			c.VerifyEnvironment = func(_ context.Context, spec EnvironmentSpec) error {
				calls++
				if spec.Family != "qwen" || spec.EnvironmentVersion != "v1" || spec.RequirementsSHA256 == "" {
					t.Fatal("missing pinned environment contract")
				}
				return nil
			}
			switch bad {
			case "missing-proof":
				c.VerifyEnvironment = nil
			case "failed-proof":
				c.VerifyEnvironment = func(context.Context, EnvironmentSpec) error { return errors.New("not installed") }
			case "platform":
				platform = func() bool { return false }
			case "bad-weight":
				write(t, filepath.Join(c.ModelRoot, "model.bin"), []byte("synthetic weightx"), 0600)
			case "bad-worker":
				write(t, filepath.Join(c.EngineRoot, "qwen/worker.py"), []byte("other"), 0600)
			case "bad-python":
				c.ExecutableSHA256 = sha([]byte("wrong"))
			case "host-python":
				p, _ := exec.LookPath("python3")
				os.Remove(c.Executable)
				os.Symlink(p, c.Executable)
			case "root-symlink":
				alias := filepath.Join(privateRoot(t), "alias")
				os.Symlink(c.EngineRoot, alias)
				c.EngineRoot = alias
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			a, e := attest(ctx, c, m, s, platform)
			if a != nil {
				defer a.Close()
			}
			if (e == nil) != (bad == "good") {
				t.Fatal("attestation acceptance", e)
			}
			if bad == "good" {
				if e = a.Check(ctx); e != nil || calls != 2 {
					t.Fatal("environment verifier was cached", e, calls)
				}
			}
		})
	}
}
func TestAttestedWeightsVersionChangeFailsEvenRestoredMtime(t *testing.T) {
	c, m, s := attestationFixture(t)
	a, e := attest(context.Background(), c, m, s, func() bool { return true })
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	path := filepath.Join(c.ModelRoot, "model.bin")
	info, _ := os.Stat(path)
	time.Sleep(time.Millisecond)
	write(t, path, []byte("synthetic weightx"), 0600)
	os.Chtimes(path, info.ModTime(), info.ModTime())
	if e = a.Check(context.Background()); e == nil {
		t.Fatal("ctime change trusted")
	}
}
func TestAttestationClosedOrRootReplacementCannotLaunch(t *testing.T) {
	c, m, s := attestationFixture(t)
	a, e := attest(context.Background(), c, m, s, func() bool { return true })
	if e != nil {
		t.Fatal(e)
	}
	a.Close()
	if a.Check(context.Background()) == nil {
		t.Fatal("closed attestation accepted")
	}
}
func TestExtractedSourceClosureMatches(t *testing.T) {
	cmd := exec.Command("python3", "../../scripts/extract-go-local-speech-engine.py", "--check")
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal("source extraction drift", e, string(out))
	}
	for _, name := range []string{"qwen/worker.py", "zonos/worker.py"} {
		raw, e := os.ReadFile("../../engines/local-speech/" + name)
		if e != nil || strings.Contains(string(raw), "dsh_core_worker") || strings.Contains(string(raw), "studio.") {
			t.Fatal("business dependency in worker")
		}
	}
}
