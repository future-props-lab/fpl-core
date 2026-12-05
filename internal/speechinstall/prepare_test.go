package speechinstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

// These child substitutes are actual executable bytes inside the synthetic
// pinned distributions. No test callback produces a successful self-test proof.
func TestMain(m *testing.M) {
	name := filepath.Base(os.Args[0])
	if name == "uv" || name == "python3" || name == "python" {
		syntheticInstallerTool(name)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func syntheticInstallerTool(name string) {
	fail := func() { os.Exit(31) }
	if os.Getenv("FPL_SYNTHETIC_HOST_SECRET") != "" || os.Getenv("UV_NO_CONFIG") != "1" || os.Getenv("UV_PYTHON_DOWNLOADS") != "never" || os.Getenv("HF_HUB_OFFLINE") != "1" {
		fail()
	}
	if os.Getenv("UV_INDEX_URL") != "https://pypi.org/simple" || os.Getenv("PIP_CONFIG_FILE") != "/dev/null" || os.Getenv("HTTP_PROXY") != "" || os.Getenv("PYTHONPATH") != "" {
		fail()
	}
	a := os.Args[1:]
	step := ""
	if name == "uv" {
		if len(a) == 4 && a[0] == "venv" && a[1] == "--python" {
			step = "venv"
			if os.MkdirAll(filepath.Join(a[3], "bin"), 0700) != nil || os.Symlink(a[2], filepath.Join(a[3], "bin", "python")) != nil {
				fail()
			}
		}
		if len(a) > 3 && a[0] == "pip" {
			if a[1] == "sync" {
				step = "dependencies"
				joined := strings.Join(a, " ")
				if !strings.Contains(joined, "--require-hashes --default-index https://pypi.org/simple") {
					fail()
				}
				if os.Getenv("UV_OFFLINE") == "1" {
					if _, e := os.Stat(filepath.Join(os.Getenv("UV_CACHE_DIR"), "fixture-wheel")); e != nil {
						fail()
					}
				}
				lock, e := os.ReadFile(a[len(a)-1])
				if e != nil || string(lock) != "synthetic frozen lock\n" {
					fail()
				}
				if os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(a[3])), "installed-module.py"), []byte("synthetic installed module"), 0600) != nil {
					fail()
				}
			} else if a[1] == "install" {
				step = "official_packages"
				for _, p := range a[len(a)-2:] {
					if _, e := os.Stat(filepath.Join(p, "pyproject.toml")); e != nil {
						fail()
					}
					if !strings.Contains(p, string(filepath.Separator)+"build-source"+string(filepath.Separator)) {
						fail()
					}
					// A real build backend may modify its working copy and
					// produce metadata. The pristine extraction must survive.
					if os.WriteFile(filepath.Join(p, "pyproject.toml"), []byte("synthetic build mutation"), 0600) != nil || os.Mkdir(filepath.Join(p, "build"), 0700) != nil || os.WriteFile(filepath.Join(p, "build", "generated.py"), []byte("synthetic derived code"), 0600) != nil {
						fail()
					}
					mode, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), "build-test-mode"))
					switch string(mode) {
					case "original":
						original := strings.Replace(p, "/build-source/", "/extracted-source/", 1)
						if os.WriteFile(filepath.Join(original, "pyproject.toml"), []byte("untrusted replacement"), 0600) != nil {
							fail()
						}
					case "escape":
						if os.Symlink("/etc/passwd", filepath.Join(p, "build", "escaped")) != nil {
							fail()
						}
					}
				}
			}
		}
	} else {
		if len(a) != 4 && len(a) != 5 || a[0] != "-I" || a[1] != "-B" {
			fail()
		}
		if len(a) == 4 && a[2] == "-c" {
			step = "dependency_check"
			if a[3] != "import mlx.core, mlx_audio, soundfile" && a[3] != "from zonos3_mlx.engine import Engine; from zonos3_mlx.scheduler import Scheduler" {
				fail()
			}
		} else if len(a) == 5 && a[3] == "--check" {
			step = "model_check"
			if data, e := os.ReadFile(filepath.Join(a[4], "model.safetensors")); e != nil || string(data) != "synthetic fixed weights" {
				fail()
			}
			if _, e := os.Stat(a[2]); e != nil {
				fail()
			}
		}
	}
	if step == "" {
		fail()
	}
	f, e := os.OpenFile(filepath.Join(os.Getenv("HOME"), "actual-command-trace"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if e != nil {
		fail()
	}
	fmt.Fprintln(f, step)
	f.Sync()
	f.Close()
	fmt.Print("synthetic tool completed")
}

var syntheticToolArchives struct {
	sync.Once
	python, uv []byte
}

func prepareFixture(t *testing.T, model string) (*Operation, PreparationOptions, *Bundle) {
	t.Helper()
	s := store(t)
	s.platform = func() bool { return true }
	c, e := localspeech.MaintenanceContract(model, "install")
	if e != nil {
		t.Fatal(e)
	}
	// Every fixture uses these same executable bytes. Compress them once; each
	// fixture still creates its own private bundle and runs the real extraction,
	// full hashing, child tools, publication and restart checks independently.
	syntheticToolArchives.Do(func() {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		binary, err := os.ReadFile(executable)
		if err != nil {
			t.Fatal(err)
		}
		syntheticToolArchives.python = archive(t, member{name: "python/bin/python3", data: string(binary), mode: 0700})
		syntheticToolArchives.uv = archive(t, member{name: "uv-aarch64-apple-darwin/uv", data: string(binary), mode: 0700})
	})
	python := append([]byte(nil), syntheticToolArchives.python...)
	uv := append([]byte(nil), syntheticToolArchives.uv...)
	weights := []byte("synthetic fixed weights")
	source := archive(t, member{name: "source/model/pyproject.toml", data: "[project]\n"}, member{name: "source/servers/mlx/pyproject.toml", data: "[project]\n"})
	artifacts := [][]byte{python, uv, weights, source}
	c.PythonArchive = localspeech.Artifact{URL: "https://fixture.invalid/python", Size: int64(len(python)), SHA256: sha(python)}
	c.UVArchive = localspeech.Artifact{URL: "https://fixture.invalid/uv", Size: int64(len(uv)), SHA256: sha(uv)}
	if model == localspeech.Zonos {
		c.OfficialSource = localspeech.Artifact{URL: "https://fixture.invalid/source", Size: int64(len(source)), SHA256: sha(source)}
	}
	c.Definition.Weights = []localspeech.Artifact{{Path: "model.safetensors", URL: "https://fixture.invalid/weights", Size: int64(len(weights)), SHA256: sha(weights)}}
	config := []byte("{\"synthetic\":true}")
	artifacts = append(artifacts, config)
	c.Definition.Weights = append(c.Definition.Weights, localspeech.Artifact{Path: "config.json", URL: "https://fixture.invalid/config", Size: int64(len(config)), SHA256: sha(config)})
	c.Definition.RequiredDiskBytes = 512 << 20
	c.DependencyTimeoutSeconds = 30
	c.ModelSelfTestTimeoutSeconds = 30
	engineRoot := privateRoot(t)
	metadata := []localspeech.EngineArtifact{}
	for _, family := range []string{"qwen", "zonos"} {
		os.Mkdir(filepath.Join(engineRoot, family), 0700)
		for _, file := range []string{"worker.py", "requirements.txt"} {
			data := []byte("synthetic worker\n")
			if file == "requirements.txt" {
				data = []byte("synthetic frozen lock\n")
			}
			relative := family + "/" + file
			os.WriteFile(filepath.Join(engineRoot, relative), data, 0600)
			metadata = append(metadata, localspeech.EngineArtifact{Relative: relative, Size: int64(len(data)), SHA256: sha(data)})
			if relative == c.RequirementsRelative {
				c.RequirementsSHA256 = sha(data)
				c.Definition.RequirementsSHA256 = sha(data)
			}
		}
	}
	s.engineFiles = func() ([]localspeech.EngineArtifact, error) {
		return append([]localspeech.EngineArtifact(nil), metadata...), nil
	}
	s.contractFor = func(id string, action string) (localspeech.InstallContract, error) {
		value, e := localspeech.MaintenanceContract(id, action)
		value.Definition.Weights = append([]localspeech.Artifact(nil), c.Definition.Weights...)
		value.Definition.RequiredDiskBytes = c.Definition.RequiredDiskBytes
		value.Definition.RequirementsSHA256 = c.Definition.RequirementsSHA256
		value.PythonArchive = c.PythonArchive
		value.UVArchive = c.UVArchive
		value.OfficialSource = c.OfficialSource
		value.RequirementsSHA256 = c.RequirementsSHA256
		value.DependencyTimeoutSeconds = c.DependencyTimeoutSeconds
		value.ModelSelfTestTimeoutSeconds = c.ModelSelfTestTimeoutSeconds
		return value, e
	}
	r := request()
	r.ModelID = model
	op, e := s.begin(context.Background(), r, scope(), c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { op.Close() })
	bundlePath := privateRoot(t)
	for _, data := range artifacts {
		if e = os.WriteFile(filepath.Join(bundlePath, sha(data)), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	bundle, e := OpenBundle(bundlePath)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { bundle.Close() })
	return op, PreparationOptions{EngineRoot: engineRoot, DependencyPolicy: SourcePinnedPyPI}, bundle
}
func TestPrepareActualSyntheticToolsAndFullInventory(t *testing.T) {
	for _, model := range []string{localspeech.QwenSmall, localspeech.Zonos} {
		t.Run(model, func(t *testing.T) {
			t.Setenv("FPL_SYNTHETIC_HOST_SECRET", "synthetic")
			t.Setenv("HTTP_PROXY", "http://synthetic.invalid")
			t.Setenv("PYTHONPATH", "synthetic")
			op, options, source := prepareFixture(t, model)
			if model == localspeech.QwenSmall {
				cache := cacheFixture(t)
				options.DependencyPolicy = ApprovedOfflineCache
				options.OfflineCache = cache
			}
			prepared, e := op.Prepare(context.Background(), options, source, scope())
			if e != nil {
				t.Fatal(e)
			}
			proof, e := prepared.Proof(context.Background(), scope())
			if e != nil || !validSHA(proof.PreparedSHA256) || proof.Bytes == 0 {
				t.Fatal("no complete prepared proof", e)
			}
			expected := 4
			if model == localspeech.Zonos {
				expected = 5
			}
			trace, e := os.ReadFile(filepath.Join(op.absolute(), "maintenance-home", "actual-command-trace"))
			if e != nil || len(strings.Fields(string(trace))) != expected {
				t.Fatal("commands were not actual owned child exits")
			}
			if len(prepared.record.Commands) != expected {
				t.Fatal("incomplete command receipts")
			}
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("prepared incorrectly became installed")
			}
			if _, e = op.Prepare(context.Background(), options, source, scope()); e == nil {
				t.Fatal("replayed prepare")
			}
			if _, e = json.Marshal(prepared); e == nil {
				t.Fatal("serialized private prepared")
			}
			if strings.Contains(fmt.Sprint(prepared), op.absolute()) {
				t.Fatal("private path leaked")
			}
			os.WriteFile(filepath.Join(op.absolute(), "environment", "unknown.py"), []byte("unknown"), 0600)
			if _, e = prepared.Proof(context.Background(), scope()); e == nil {
				t.Fatal("unknown executable adopted")
			}
		})
	}
}
func TestPrepareMissingPolicyAndCacheBeforeExecution(t *testing.T) {
	s := store(t)
	op, e := s.Begin(context.Background(), request(), scope())
	if e != nil {
		t.Fatal(e)
	}
	defer op.Close()
	for _, options := range []PreparationOptions{{}, {DependencyPolicy: ApprovedOfflineCache}, {DependencyPolicy: SourcePinnedPyPI, OfflineCache: &DependencyCache{}}} {
		if _, e = op.Prepare(context.Background(), options, nil, scope()); e == nil {
			t.Fatal("implicit dependency approval")
		}
	}
	if _, e = os.Stat(filepath.Join(op.absolute(), "prepare-issued.json")); !os.IsNotExist(e) {
		t.Fatal("invalid policy wrote before preflight")
	}
}
func TestPrepareLateObserverRetainsProofButNoPublish(t *testing.T) {
	op, options, source := prepareFixture(t, localspeech.QwenSmall)
	var preparedObserved atomic.Bool
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "prepared" {
			preparedObserved.Store(true)
			return errors.New("lost")
		}
		return nil
	}
	p, e := op.Prepare(context.Background(), options, source, sc)
	if e == nil || p == nil || !preparedObserved.Load() {
		t.Fatal("lost real complete proof", e)
	}
	if _, e = p.Proof(context.Background(), scope()); e != nil {
		t.Fatal(e)
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("late lost ack cleared gate")
	}
}

func TestPrepareIncompleteApprovedCacheFailsActualOfflineCommand(t *testing.T) {
	op, options, source := prepareFixture(t, localspeech.QwenSmall)
	p := privateRoot(t)
	os.WriteFile(filepath.Join(p, "unrelated-wheel"), []byte("approved but insufficient"), 0600)
	r, _ := os.OpenRoot(p)
	tree, e := inventoryTree(context.Background(), r, p, []string{"."}, maxDependencyCacheBytes, scope())
	r.Close()
	if e != nil {
		t.Fatal(e)
	}
	cache, e := OpenDependencyCache(context.Background(), p, tree.inventory.SHA256, scope())
	if e != nil {
		t.Fatal(e)
	}
	defer cache.Close()
	options.DependencyPolicy = ApprovedOfflineCache
	options.OfflineCache = cache
	if prepared, e := op.Prepare(context.Background(), options, source, scope()); e == nil || prepared != nil {
		t.Fatal("incomplete cache became prepared")
	}
	raw, e := read(op.dir, "command-dependencies.json")
	var proof commandProof
	if e != nil || decode(raw, &proof) != nil || proof.Phase != "failed" || !proof.Attempted {
		t.Fatal("did not retain actual offline dependency rejection")
	}
	if _, e = os.Stat(filepath.Join(op.absolute(), "command-model_check.json")); !os.IsNotExist(e) {
		t.Fatal("model load attempted after failed dependencies")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("lost failure gate")
	}
}
