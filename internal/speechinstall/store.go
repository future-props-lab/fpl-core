// Package speechinstall holds subordinate, private installation evidence. It
// owns no enabled-model configuration, task queue, credentials or HTTP API.
package speechinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/google/uuid"
)

const markerName = ".speech-install-v1.json"
const intentName = "intent.json"
const recordLimit = 128 << 10

type Request struct {
	TaskID                 string `json:"task_id"`
	RequestID              string `json:"request_id"`
	ModelID                string `json:"model_id"`
	Action                 string `json:"action"`
	ExpectedConfigRevision int64  `json:"expected_config_revision"`
}

// Check is the owner's fresh authority, original revision and maintenance/idle
// fence. Observe persists small private facts on that original management task.
type Scope struct {
	Check   func(context.Context) error
	Observe func(Observation) error
}
type Observation struct {
	OperationID, RequestSHA256, ContractSHA256, Phase, ArtifactSHA256 string
	Bytes                                                             int64
}

func (Observation) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private speech installation observation>")
}
func (Observation) MarshalJSON() ([]byte, error) { return nil, problem("private_install_observation") }
func (o Observation) PrivateJSON() ([]byte, error) {
	type plain Observation
	return json.Marshal(plain(o))
}

type rootMarker struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
}
type intent struct {
	Version        int     `json:"version"`
	RootID         string  `json:"root_id"`
	OperationID    string  `json:"operation_id"`
	Request        Request `json:"request"`
	RequestSHA256  string  `json:"request_sha256"`
	ContractSHA256 string  `json:"contract_sha256"`
	Phase          string  `json:"phase"`
}
type Summary struct {
	Pending        bool   `json:"pending"`
	Phase          string `json:"phase,omitempty"`
	RequestSHA256  string `json:"request_sha256,omitempty"`
	ContractSHA256 string `json:"contract_sha256,omitempty"`
}
type Store struct {
	path        string
	root        *os.Root
	dir         *privatefile.Directory
	info        os.FileInfo
	marker      rootMarker
	markerRaw   []byte
	closed      atomic.Bool
	once        sync.Once
	closeErr    error
	contractFor func(string, string) (localspeech.InstallContract, error)
	engineFiles func() ([]localspeech.EngineArtifact, error)
	platform    func() bool
}

func (*Store) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private speech installation store>") }
func (*Store) MarshalJSON() ([]byte, error) { return nil, problem("private_install_store") }
func problem(code string) error {
	return fault.New(409, code, "本地语音安装证据尚未确认；保留原文件")
}
func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func validSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func validID(s string) bool {
	id, e := uuid.Parse(s)
	return e == nil && id != uuid.Nil && id.String() == s
}
func decode(b []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if len(b) > recordLimit || d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return problem("install_record_invalid")
	}
	return nil
}
func check(ctx context.Context, s Scope) error {
	if ctx.Err() != nil || s.Check == nil || s.Observe == nil {
		return problem("install_authority_unavailable")
	}
	if s.Check(ctx) != nil {
		return problem("install_authority_unavailable")
	}
	return ctx.Err()
}
func syncRoot(r *os.Root) error {
	f, e := r.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func exclusive(r *os.Root, name string, b []byte) error {
	f, e := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, we := f.Write(b)
	se := f.Sync()
	ce := f.Close()
	return errors.Join(we, se, ce, syncRoot(r))
}
func read(d *privatefile.Directory, name string) ([]byte, error) {
	f, e := d.Open(name, recordLimit)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil || i.Mode().Perm() != 0600 {
		return nil, problem("install_record_permissions")
	}
	raw, e := io.ReadAll(io.LimitReader(f, recordLimit+1))
	if e != nil || len(raw) > recordLimit {
		return nil, problem("install_record_invalid")
	}
	return raw, nil
}

// Initialize never adopts an existing directory, even an empty one. Failure
// leaves the exclusively created partial directory for explicit inspection.
func Initialize(path string) (*Store, error) {
	parent, e := privatefile.CheckRoot(filepath.Dir(path))
	if e != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) != parent {
		return nil, problem("install_root_invalid")
	}
	owner, e := os.OpenRoot(parent)
	if e != nil {
		return nil, problem("install_root_invalid")
	}
	defer owner.Close()
	name := filepath.Base(path)
	if e = owner.Mkdir(name, 0700); e != nil {
		return nil, problem("install_root_exists")
	}
	r, e := owner.OpenRoot(name)
	if e != nil {
		return nil, problem("install_root_unconfirmed")
	}
	defer r.Close()
	raw, _ := json.Marshal(rootMarker{1, uuid.NewString()})
	if e = exclusive(r, markerName, raw); e != nil {
		return nil, problem("install_root_unconfirmed")
	}
	if e = syncRoot(owner); e != nil {
		return nil, problem("install_root_unconfirmed")
	}
	return Open(path)
}
func Open(path string) (*Store, error) {
	actual, e := privatefile.CheckRoot(path)
	if e != nil || actual != path {
		return nil, problem("install_root_invalid")
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		return nil, problem("install_root_invalid")
	}
	d, e := privatefile.OpenDirectory(filepath.Dir(path), filepath.Base(path), false)
	if e != nil {
		r.Close()
		return nil, problem("install_root_invalid")
	}
	s := &Store{path: path, root: r, dir: d, contractFor: localspeech.MaintenanceContract, engineFiles: localspeech.EngineArtifacts, platform: platformCompatible}
	accepted := false
	defer func() {
		if !accepted {
			s.Close()
		}
	}()
	s.info, e = r.Stat(".")
	if e != nil {
		return nil, problem("install_root_invalid")
	}
	s.markerRaw, e = read(d, markerName)
	if e != nil || decode(s.markerRaw, &s.marker) != nil || s.marker.Version != 1 || !validID(s.marker.ID) {
		return nil, problem("install_marker_invalid")
	}
	if e = s.check(); e != nil {
		return nil, e
	}
	accepted = true
	return s, nil
}
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() {
		s.closed.Store(true)
		var a, b error
		if s.dir != nil {
			a = s.dir.Close()
		}
		if s.root != nil {
			b = s.root.Close()
		}
		s.closeErr = errors.Join(a, b)
	})
	return s.closeErr
}
func (s *Store) check() error {
	if s == nil || s.closed.Load() || s.root == nil || s.dir == nil {
		return problem("install_store_closed")
	}
	actual, e := privatefile.CheckRoot(s.path)
	named, ne := os.Lstat(s.path)
	held, he := s.root.Stat(".")
	if e != nil || ne != nil || he != nil || actual != s.path || !os.SameFile(named, s.info) || !os.SameFile(held, s.info) {
		return problem("install_root_changed")
	}
	raw, e := read(s.dir, markerName)
	if e != nil || !bytes.Equal(raw, s.markerRaw) {
		return problem("install_marker_changed")
	}
	other, e := s.root.Open(markerName)
	if e != nil {
		return problem("install_marker_changed")
	}
	defer other.Close()
	raw, e = io.ReadAll(io.LimitReader(other, recordLimit+1))
	if e != nil || !bytes.Equal(raw, s.markerRaw) {
		return problem("install_marker_changed")
	}
	return nil
}
func (s *Store) loadIntent() (intent, []byte, error) {
	var v intent
	raw, e := read(s.dir, intentName)
	if e != nil {
		return v, nil, e
	}
	if decode(raw, &v) != nil || v.Version != 1 || v.RootID != s.marker.ID || !validID(v.OperationID) || v.Phase != "started" || !validRequest(v.Request) || !validSHA(v.ContractSHA256) {
		return v, nil, problem("install_intent_invalid")
	}
	r, _ := json.Marshal(v.Request)
	if sha(r) != v.RequestSHA256 {
		return v, nil, problem("install_intent_invalid")
	}
	c, e := s.contractFor(v.Request.ModelID, v.Request.Action)
	if e != nil {
		return v, nil, problem("install_contract_changed")
	}
	contract, _ := json.Marshal(c)
	if sha(contract) != v.ContractSHA256 {
		return v, nil, problem("install_contract_changed")
	}
	return v, raw, nil
}
func validRequest(r Request) bool {
	return validID(r.TaskID) && utf8.ValidString(r.RequestID) && len(r.RequestID) > 0 && len(r.RequestID) <= 160 && r.ExpectedConfigRevision >= 0 && (r.Action == "install" || r.Action == "repair" || r.Action == "uninstall")
}

// Inspect is read-only and never turns an interrupted intent into ready state.
func (s *Store) Inspect(ctx context.Context) (Summary, error) {
	if ctx.Err() != nil {
		return Summary{}, ctx.Err()
	}
	if e := s.check(); e != nil {
		return Summary{}, e
	}
	v, _, e := s.loadIntent()
	if os.IsNotExist(e) {
		if e = s.checkNames(""); e != nil {
			return Summary{}, e
		}
		return Summary{}, nil
	}
	if e != nil {
		return Summary{}, e
	}
	if e = s.checkNames("operation-" + v.OperationID); e != nil {
		return Summary{}, e
	}
	return Summary{true, v.Phase, v.RequestSHA256, v.ContractSHA256}, nil
}
func (s *Store) checkNames(operation string) error { return s.registeredNames(operation) }
func (s *Store) CheckGate(ctx context.Context) error {
	v, e := s.Inspect(ctx)
	if e != nil {
		return e
	}
	if v.Pending {
		return problem("install_pending")
	}
	return nil
}

type Operation struct {
	store            *Store
	record           intent
	intentRaw        []byte
	contract         localspeech.InstallContract
	root             *os.Root
	dir              *privatefile.Directory
	info             os.FileInfo
	closed           atomic.Bool
	preparing        atomic.Bool
	publicationPhase atomic.Uint32
	prepareDone      chan struct{}
	once             sync.Once
	serial           chan struct{}
	closeErr         error
	life             context.Context
	cancelLife       context.CancelFunc
	childMu          sync.Mutex
	child            *process.DuplexSession
}

func (*Operation) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private live speech installation>") }
func (*Operation) MarshalJSON() ([]byte, error) { return nil, problem("private_install_operation") }

// Begin gives only this new call a live staging capability. Reopening the store
// or repeating even the exact request sees a pending gate, not a replay permit.
func (s *Store) Begin(ctx context.Context, r Request, scope Scope) (*Operation, error) {
	c, e := localspeech.MaintenanceContract(r.ModelID, r.Action)
	if e != nil {
		return nil, problem("install_request_invalid")
	}
	return s.begin(ctx, r, scope, c)
}
func (s *Store) begin(ctx context.Context, r Request, scope Scope, c localspeech.InstallContract) (*Operation, error) {
	if !validRequest(r) || r.ModelID != c.Definition.ID || r.Action != c.Action {
		return nil, problem("install_request_invalid")
	}
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := s.CheckGate(ctx); e != nil {
		return nil, e
	}
	req, _ := json.Marshal(r)
	contract, _ := json.Marshal(c)
	v := intent{1, s.marker.ID, uuid.NewString(), r, sha(req), sha(contract), "started"}
	raw, _ := json.Marshal(v)
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	_, e := s.dir.Replace(ctx, intentName, bytes.NewReader(raw), recordLimit, func(old *os.File) error {
		if old != nil {
			return problem("install_pending")
		}
		return s.check()
	})
	if e != nil {
		return nil, problem("install_intent_unconfirmed")
	}
	if e = scope.Observe(Observation{OperationID: v.OperationID, RequestSHA256: v.RequestSHA256, ContractSHA256: v.ContractSHA256, Phase: "started"}); e != nil {
		return nil, problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return nil, e
	}
	if e = s.check(); e != nil {
		return nil, e
	}
	name := "operation-" + v.OperationID
	if e = s.root.Mkdir(name, 0700); e != nil {
		return nil, problem("install_operation_unconfirmed")
	}
	if e = syncRoot(s.root); e != nil {
		return nil, problem("install_operation_unconfirmed")
	}
	root, e := s.root.OpenRoot(name)
	if e != nil {
		return nil, problem("install_operation_unconfirmed")
	}
	dir, e := s.dir.Child(name, false)
	if e != nil {
		root.Close()
		return nil, problem("install_operation_unconfirmed")
	}
	op := &Operation{store: s, record: v, intentRaw: raw, contract: c, root: root, dir: dir, serial: make(chan struct{}, 1), prepareDone: make(chan struct{})}
	op.life, op.cancelLife = context.WithCancel(context.Background())
	op.info, e = root.Stat(".")
	if e != nil {
		op.Close()
		return nil, problem("install_operation_unconfirmed")
	}
	if e = exclusive(root, "operation.json", raw); e != nil {
		op.Close()
		return nil, problem("install_operation_unconfirmed")
	}
	if e = op.check(); e != nil {
		op.Close()
		return nil, e
	}
	return op, nil
}
func (o *Operation) Close() error {
	if o == nil {
		return nil
	}
	o.once.Do(func() {
		o.closed.Store(true)
		childErr := o.stopChild()
		var a, b error
		if o.dir != nil {
			a = o.dir.Close()
		}
		if o.root != nil {
			b = o.root.Close()
		}
		o.closeErr = errors.Join(a, b, childErr)
	})
	return o.closeErr
}
func (o *Operation) check() error { return o.checkCurrent(false) }
func (o *Operation) checkCurrent(allowClosing bool) error {
	if !allowClosing && o != nil && o.publicationPhase.Load() == 2 {
		return problem("install_operation_closing")
	}
	if o == nil || o.closed.Load() || o.root == nil || o.dir == nil {
		return problem("install_operation_closed")
	}
	if e := o.store.check(); e != nil {
		return e
	}
	_, raw, e := o.store.loadIntent()
	if e != nil || !bytes.Equal(raw, o.intentRaw) {
		return problem("install_intent_changed")
	}
	name := "operation-" + o.record.OperationID
	named, e := o.store.root.Lstat(name)
	held, he := o.root.Stat(".")
	if e != nil || he != nil || !os.SameFile(named, o.info) || !os.SameFile(held, o.info) {
		return problem("install_operation_changed")
	}
	raw, e = read(o.dir, "operation.json")
	if e != nil || !bytes.Equal(raw, o.intentRaw) {
		return problem("install_operation_changed")
	}
	return nil
}
func (o *Operation) enter(ctx context.Context) error {
	if o == nil || o.closed.Load() || o.serial == nil || o.root == nil || o.publicationPhase.Load() == 2 {
		return problem("install_operation_closed")
	}
	select {
	case o.serial <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
