package localspeech

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

//go:embed manifest.json
var pinnedManifest []byte

//go:embed source-manifest.json
var pinnedSource []byte

type Artifact struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Path   string `json:"path,omitempty"`
}
type modelDefinition struct {
	ID                 string     `json:"id"`
	Revision           string     `json:"revision"`
	EnvironmentVersion string     `json:"environment_version"`
	Files              []Artifact `json:"files"`
	Source             Artifact   `json:"source"`
}
type manifest struct {
	Version      int    `json:"version"`
	MinimumMacOS string `json:"minimum_macos"`
	Python, UV   Artifact
	Models       []modelDefinition `json:"models"`
}
type sourceManifest struct {
	Files []struct {
		Output string `json:"output"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
}

// EnvironmentSpec describes the pinned installer contract. A verifier must
// check its own published installation receipt, exact environment files and
// dependency self-test. It must not install, download or infer readiness from
// directory existence. No verifier means not ready. Paths are private.
type EnvironmentSpec struct {
	EnvironmentRoot, InterpreterRoot, Executable, ExecutableSHA256 string
	Family, EnvironmentVersion, RequirementsSHA256                 string
	PythonArchive, UVArchive, OfficialSource                       Artifact
}

func (EnvironmentSpec) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private local speech environment>")
}
func (EnvironmentSpec) MarshalJSON() ([]byte, error) {
	return nil, problem("private_speech_environment")
}

type RuntimeConfig struct {
	EngineRoot, EnvironmentRoot, InterpreterRoot, Executable, ExecutableSHA256, ModelRoot, ModelID string
	VerifyEnvironment                                                                              func(context.Context, EnvironmentSpec) error
}

func (RuntimeConfig) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private local speech runtime>") }
func (RuntimeConfig) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_runtime") }

type heldFile struct {
	path string
	file *os.File
	info os.FileInfo
}
type heldRoot struct {
	path string
	root *os.Root
	info os.FileInfo
}
type Attestation struct {
	mu                                          sync.Mutex
	closed                                      bool
	model, worker, executable, environment, key string
	spec                                        EnvironmentSpec
	verify                                      func(context.Context, EnvironmentSpec) error
	roots                                       []heldRoot
	files                                       []heldFile
	executableLink                              string
}

func (*Attestation) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private attested local speech runtime>")
}
func (*Attestation) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_attestation") }
func (a *Attestation) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil
	}
	a.closed = true
	var err error
	for _, f := range a.files {
		if e := f.file.Close(); e != nil {
			err = problem("runtime_close_unconfirmed")
		}
	}
	for _, r := range a.roots {
		if e := r.root.Close(); e != nil {
			err = problem("runtime_close_unconfirmed")
		}
	}
	return err
}
func sha(raw []byte) string { v := sha256.Sum256(raw); return hex.EncodeToString(v[:]) }
func validSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func version(a, b os.FileInfo) bool {
	if a == nil || b == nil || !os.SameFile(a, b) || a.Size() != b.Size() || a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) {
		return false
	}
	sa, ok := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return ok && ok2 && sameChangeTime(sa, sb)
}
func (a *Attestation) checkFiles() error {
	for _, r := range a.roots {
		info, e := os.Lstat(r.path)
		held, he := r.root.Stat(".")
		if e != nil || he != nil || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, r.info) || !os.SameFile(held, r.info) {
			return problem("runtime_root_changed")
		}
	}
	for _, f := range a.files {
		current, e := os.Lstat(f.path)
		held, he := f.file.Stat()
		real, re := filepath.EvalSymlinks(f.path)
		if e != nil || he != nil || re != nil || real != f.path || !version(f.info, current) || !version(f.info, held) {
			return problem("runtime_file_changed")
		}
	}
	resolved, e := filepath.EvalSymlinks(a.executableLink)
	if e != nil || resolved != a.executable {
		return problem("runtime_interpreter_changed")
	}
	return nil
}
func (a *Attestation) Check(ctx context.Context) error {
	if a == nil {
		return problem("runtime_attestation_required")
	}
	// External callbacks are never invoked while an internal lock is held.
	if ctx.Err() != nil {
		return problem("runtime_check_cancelled")
	}
	if a.verify == nil || a.verify(ctx, a.spec) != nil {
		return problem("runtime_environment_not_ready")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return problem("runtime_attestation_closed")
	}
	return a.checkFiles()
}

// Attest performs initial full hashes. Subsequent checks retain FDs and compare
// inode, ctime, mtime, size and named paths; changes fail closed, never re-adopt.
func Attest(ctx context.Context, c RuntimeConfig) (*Attestation, error) {
	return attest(ctx, c, pinnedManifest, pinnedSource, platformCompatible)
}
func attest(ctx context.Context, c RuntimeConfig, modelJSON, sourceJSON []byte, platform func() bool) (*Attestation, error) {
	if c.VerifyEnvironment == nil || !validSHA(c.ExecutableSHA256) || !platform() {
		return nil, problem("runtime_not_ready")
	}
	var m manifest
	var src sourceManifest
	if json.Unmarshal(modelJSON, &m) != nil || json.Unmarshal(sourceJSON, &src) != nil || m.Version != 1 || m.MinimumMacOS != "15.0" {
		return nil, problem("runtime_manifest_invalid")
	}
	var model modelDefinition
	for _, v := range m.Models {
		if v.ID == c.ModelID {
			model = v
		}
	}
	family := "qwen"
	if c.ModelID == Zonos {
		family = "zonos"
	}
	kind := "local_" + family + "_tts"
	if !validModel(kind, c.ModelID) || len(model.Files) == 0 {
		return nil, problem("runtime_model_invalid")
	}
	a := &Attestation{model: c.ModelID, verify: c.VerifyEnvironment, executableLink: c.Executable, environment: c.EnvironmentRoot}
	success := false
	defer func() {
		if !success {
			a.Close()
		}
	}()
	for _, p := range []string{c.EngineRoot, c.EnvironmentRoot, c.InterpreterRoot, c.ModelRoot} {
		if !filepath.IsAbs(p) {
			return nil, problem("runtime_root_invalid")
		}
		real, e := filepath.EvalSymlinks(p)
		if e != nil || real != p {
			return nil, problem("runtime_root_invalid")
		}
		if p == c.EnvironmentRoot || p == c.InterpreterRoot {
			if _, e = privatefile.CheckRoot(p); e != nil {
				return nil, problem("runtime_root_not_private")
			}
		}
		root, e := os.OpenRoot(p)
		if e != nil {
			return nil, problem("runtime_root_unavailable")
		}
		info, e := root.Stat(".")
		if e != nil {
			root.Close()
			return nil, problem("runtime_root_unavailable")
		}
		a.roots = append(a.roots, heldRoot{p, root, info})
	}
	var requirements string
	for _, f := range src.Files {
		if f.Output == family+"/requirements.txt" {
			requirements = f.SHA256
		}
		if e := a.addFile(ctx, c.EngineRoot, f.Output, f.SHA256, f.Size); e != nil {
			return nil, e
		}
	}
	if !validSHA(requirements) {
		return nil, problem("runtime_lock_missing")
	}
	a.worker = filepath.Join(c.EngineRoot, family, "worker.py")
	for _, f := range model.Files {
		if e := a.addFile(ctx, c.ModelRoot, f.Path, f.SHA256, f.Size); e != nil {
			return nil, e
		}
	}
	if !filepath.IsAbs(c.Executable) || !within(c.EnvironmentRoot, c.Executable) {
		return nil, problem("runtime_interpreter_invalid")
	}
	target, e := filepath.EvalSymlinks(c.Executable)
	if e != nil || !within(c.InterpreterRoot, target) {
		return nil, problem("runtime_interpreter_invalid")
	}
	rel, e := filepath.Rel(c.InterpreterRoot, target)
	if e != nil {
		return nil, problem("runtime_interpreter_invalid")
	}
	// Its extracted executable digest comes from the mandatory owning installer's
	// receipt; the fixed Python archive digest alone does not prove a live venv.
	if e = a.addFile(ctx, c.InterpreterRoot, rel, c.ExecutableSHA256, -1); e != nil {
		return nil, e
	}
	a.executable = target
	info, e := os.Stat(target)
	if e != nil || info.Mode().Perm()&0111 == 0 {
		return nil, problem("runtime_interpreter_invalid")
	}
	a.spec = EnvironmentSpec{EnvironmentRoot: c.EnvironmentRoot, InterpreterRoot: c.InterpreterRoot, Executable: c.Executable, ExecutableSHA256: c.ExecutableSHA256, Family: family, EnvironmentVersion: model.EnvironmentVersion, RequirementsSHA256: requirements, PythonArchive: m.Python, UVArchive: m.UV, OfficialSource: model.Source}
	if family == "qwen" {
		a.spec.EnvironmentVersion = "v1"
	}
	if e = a.Check(ctx); e != nil {
		return nil, e
	}
	a.key = sha([]byte(c.ModelID + "\x00" + c.ModelRoot + "\x00" + target + "\x00" + requirements))
	success = true
	return a, nil
}
func within(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func (a *Attestation) addFile(ctx context.Context, root, relative, expected string, size int64) error {
	if !validSHA(expected) || relative == "" || filepath.IsAbs(relative) || strings.Contains(relative, "\\") {
		return problem("runtime_file_invalid")
	}
	path := filepath.Join(root, relative)
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path || !within(root, path) {
		return problem("runtime_file_invalid")
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return problem("runtime_file_unavailable")
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() < 0 || (size >= 0 && info.Size() != size) {
		f.Close()
		return problem("runtime_file_invalid")
	}
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for {
		if ctx.Err() != nil {
			f.Close()
			return problem("runtime_check_cancelled")
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			f.Close()
			return problem("runtime_file_unavailable")
		}
	}
	after, e := f.Stat()
	if e != nil || !version(info, after) || hex.EncodeToString(h.Sum(nil)) != expected {
		f.Close()
		return problem("runtime_file_integrity")
	}
	a.files = append(a.files, heldFile{path, f, info})
	return nil
}
