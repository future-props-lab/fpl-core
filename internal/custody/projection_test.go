package custody

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const visualApp = "dsh-visual-workshop"
const videoApp = "dsh-video-editor"

func projectionRequest(r ImportRequest) ProjectionRequest {
	return ProjectionRequest{AssetID: r.AssetID, ResourceKind: "project", ResourceID: "provider-owned-project", ResourceRevision: 7, ProviderReceiptSHA256: digest([]byte("actual synthetic provider receipt")), PlanSHA256: digest([]byte("actual synthetic source plan")), Source: r.Source, Mode: CurrentProjection}
}
func allowProvider(context.Context, Projection) (ProviderReceiptState, error) {
	return ProviderReceiptState{State: "committed", CurrentEligible: true}, nil
}
func allowScope(context.Context, ReadScope) error       { return nil }
func allowActivation(context.Context, Projection) error { return nil }
func published(t *testing.T, s *Store, r ImportRequest, app string) Projection {
	t.Helper()
	port, e := s.Provider(r.Owner, app, allowProvider)
	if e != nil {
		t.Fatal(e)
	}
	p, e := port.Project(background, projectionRequest(r))
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func readRequest(p Projection) ReadRequest {
	return ReadRequest{p.AssetID, p.ResourceKind, p.ResourceID, p.ResourceRevision, p.Mode}
}
func scoped(t *testing.T, s *Store, owner, app string, authorize ScopeAuthorizer, activation ActivationChecker, policy ReadPolicy) *ScopedReader {
	t.Helper()
	reader, e := s.Reader(owner, app, authorize, activation, policy)
	if e != nil {
		t.Fatal(e)
	}
	return reader
}
func imported(t *testing.T, s *Store) (ImportRequest, []byte) {
	t.Helper()
	body := []byte("中文 imported original\n")
	r := request(body)
	r.Disposition = Quarantined
	if receipt, e := s.Import(background, r, source(t, body)); e != nil || receipt.State != "committed" {
		t.Fatal(receipt, e)
	}
	return r, body
}
func TestProjectionRequiresTrustedReceiptExactScopeAndImmutableFacts(t *testing.T) {
	s, _ := fixture(t)
	r, _ := imported(t, s)
	req := projectionRequest(r)
	if _, e := s.Provider(r.Owner, visualApp, nil); e == nil {
		t.Fatal("missing trusted verifier")
	}
	for _, app := range []string{"", "../unknown", "not registered", "UPPERCASE", "foo/bar", "a"} {
		if _, e := s.Provider(r.Owner, app, allowProvider); e == nil {
			t.Fatal("invalid application ID", app)
		}
	}
	for _, state := range []ProviderReceiptState{{State: "unknown", CurrentEligible: true}, {State: "preparing", CurrentEligible: true}, {State: "unassigned", CurrentEligible: true}, {State: "deferred", CurrentEligible: true}, {State: "committed", CurrentEligible: false}} {
		port, _ := s.Provider(r.Owner, visualApp, func(context.Context, Projection) (ProviderReceiptState, error) { return state, nil })
		if _, e := port.Project(background, req); e == nil {
			t.Fatal("unconfirmed state promoted", state)
		}
	}
	denied := errors.New("provider receipt revoked")
	port, _ := s.Provider(r.Owner, visualApp, func(context.Context, Projection) (ProviderReceiptState, error) { return ProviderReceiptState{}, denied })
	if _, e := port.Project(background, req); !errors.Is(e, denied) {
		t.Fatal(e)
	}
	port, _ = s.Provider(r.Owner, visualApp, allowProvider)
	wrong := req
	wrong.Source.AssetsSHA256 = digest([]byte("different source"))
	if _, e := port.Project(background, wrong); e == nil {
		t.Fatal("foreign source")
	}
	if n := countRows(t, s, "custody_provider_projections"); n != 0 {
		t.Fatal("unverified projection persisted", n)
	}
	first, e := port.Project(background, req)
	if e != nil {
		t.Fatal(e)
	}
	repeat, e := port.Project(background, req)
	if e != nil || repeat != first {
		t.Fatal("repeat", e)
	}
	wrong = req
	wrong.ProviderReceiptSHA256 = digest([]byte("another receipt"))
	if _, e := port.Project(background, wrong); e == nil {
		t.Fatal("rebound immutable proof")
	}
	if n := countRows(t, s, "custody_provider_projections"); n != 1 {
		t.Fatal(n)
	}
	alias, e := s.InspectAlias(background, r.Owner, r.AssetID)
	if e != nil || alias.Disposition != Quarantined {
		t.Fatal("projection changed original alias disposition", e)
	}
	if countRows(t, s, "custody_holds") != 1 || countRows(t, s, "asset_reference_pins") != 0 || countRows(t, s, "asset_prepared_pins") != 0 {
		t.Fatal("baseline became pin/hold release")
	}
}
func TestScopedReadRejectsMissingProjectionForeignOwnerApplicationAndActivation(t *testing.T) {
	s, _ := fixture(t)
	r, body := imported(t, s)
	if _, e := s.Reader(r.Owner, visualApp, nil, allowActivation, ReadPolicy{}); e == nil {
		t.Fatal("no authorizer")
	}
	if _, e := s.Reader(r.Owner, visualApp, allowScope, nil, ReadPolicy{}); e == nil {
		t.Fatal("no activation authority")
	}
	port := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	scope := Projection{Owner: r.Owner, Application: visualApp, ProjectionRequest: projectionRequest(r)}
	if f, _, e := port.Open(background, readRequest(scope)); e == nil || f != nil {
		t.Fatal("alias alone granted read")
	}
	p := published(t, s, r, visualApp)
	for _, foreign := range [][2]string{{"other-owner", visualApp}, {r.Owner, videoApp}} {
		reader := scoped(t, s, foreign[0], foreign[1], allowScope, allowActivation, ReadPolicy{})
		if f, _, e := reader.Open(background, readRequest(p)); e == nil || f != nil {
			t.Fatal("cross owner/application read")
		}
	}
	denied := errors.New("account not activated")
	reader := scoped(t, s, r.Owner, visualApp, allowScope, func(context.Context, Projection) error { return denied }, ReadPolicy{})
	if f, _, e := reader.Open(background, readRequest(p)); !errors.Is(e, denied) || f != nil {
		t.Fatal("inactive read", e)
	}
	f, m, e := port.Open(background, readRequest(p))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	actual, e := io.ReadAll(f)
	if e != nil || !bytes.Equal(actual, body) || m.AssetID != r.AssetID || m.SHA256 != r.SHA256 || m.Projection != p || m.Filename != r.Filename {
		t.Fatal("original metadata/bytes", m, e)
	}
	// An explicit second provider receipt may reference the same physical blob,
	// without acquiring the first application's projection or copying bytes.
	vp := published(t, s, r, videoApp)
	vf, _, e := scoped(t, s, r.Owner, videoApp, allowScope, allowActivation, ReadPolicy{}).Open(background, readRequest(vp))
	if e != nil {
		t.Fatal(e)
	}
	vf.Close()
	if countRows(t, s, "visual_assets") != 1 {
		t.Fatal("copied per application")
	}
}
func TestHistoricalPolicyNeverElevatesToCurrent(t *testing.T) {
	s, _ := fixture(t)
	r, _ := imported(t, s)
	req := projectionRequest(r)
	req.Mode = HistoricalProjection
	port, _ := s.Provider(r.Owner, visualApp, func(context.Context, Projection) (ProviderReceiptState, error) {
		return ProviderReceiptState{State: "committed", CurrentEligible: false}, nil
	})
	p, e := port.Project(background, req)
	if e != nil {
		t.Fatal(e)
	}
	reader := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	if f, _, e := reader.Open(background, readRequest(p)); e == nil || f != nil {
		t.Fatal("history lacked policy")
	}
	deny := errors.New("historical access denied")
	reader = scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{Historical: func(context.Context, Projection) error { return deny }})
	if f, _, e := reader.Open(background, readRequest(p)); !errors.Is(e, deny) || f != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	reader = scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{Historical: func(context.Context, Projection) error { calls.Add(1); return nil }})
	f, _, e := reader.Open(background, readRequest(p))
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
	if calls.Load() != 2 {
		t.Fatal("historical policy not fresh at both edges")
	}
	current := readRequest(p)
	current.Mode = CurrentProjection
	if f, _, e := reader.Open(background, current); e == nil || f != nil {
		t.Fatal("history elevated current")
	}
}
func TestReadFreshRevocationAndCancellationReturnNoDescriptor(t *testing.T) {
	for _, which := range []string{"before", "late-scope", "late-activation", "cancel"} {
		t.Run(which, func(t *testing.T) {
			s, _ := fixture(t)
			r, _ := imported(t, s)
			p := published(t, s, r, visualApp)
			denied := errors.New("fresh scope revoked")
			ctx, cancel := context.WithCancel(background)
			defer cancel()
			a, b := 0, 0
			auth := func(context.Context, ReadScope) error {
				a++
				if which == "before" || which == "late-scope" && a == 3 {
					return denied
				}
				return nil
			}
			activate := func(context.Context, Projection) error {
				b++
				if which == "late-activation" && b == 2 {
					return denied
				}
				if which == "cancel" && b == 2 {
					cancel()
				}
				return nil
			}
			reader := scoped(t, s, r.Owner, visualApp, auth, activate, ReadPolicy{})
			f, m, e := reader.Open(ctx, readRequest(p))
			if e == nil || f != nil || m.AssetID != "" {
				t.Fatal("revocation/cancel exposed FD", e)
			}
		})
	}
}
func originalPath(t *testing.T, s *Store, r ImportRequest) string {
	t.Helper()
	blob, e := s.blob(background, r.Owner, r.SHA256)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.originals.Describe(background, r.Owner, blob.id)
	if e != nil {
		t.Fatal(e)
	}
	var result string
	filepath.WalkDir(filepath.Join(s.root, "objects"), func(path string, entry os.DirEntry, e error) error {
		if e == nil && !entry.IsDir() && entry.Name() == a.StorageKey {
			result = path
		}
		return e
	})
	if result == "" {
		t.Fatal("missing physical original")
	}
	return result
}
func TestReadFullSHAAndFinalFDVersionRejectCorruptionAndSymlinks(t *testing.T) {
	for _, which := range []string{"bytes", "symlink", "late-change", "late-parent-link"} {
		t.Run(which, func(t *testing.T) {
			s, _ := fixture(t)
			r, body := imported(t, s)
			p := published(t, s, r, visualApp)
			path := originalPath(t, s, r)
			replacement := bytes.Repeat([]byte{'x'}, len(body))
			if which == "bytes" {
				os.WriteFile(path, replacement, 0600)
			}
			if which == "symlink" {
				os.Rename(path, path+".old")
				os.Symlink(path+".old", path)
			}
			calls := 0
			activate := func(context.Context, Projection) error {
				calls++
				if calls == 2 {
					switch which {
					case "late-change":
						return os.WriteFile(path, replacement, 0600)
					case "late-parent-link":
						parent := filepath.Dir(path)
						if e := os.Rename(parent, parent+".held"); e != nil {
							return e
						}
						return os.Symlink(parent+".held", parent)
					}
				}
				return nil
			}
			f, _, e := scoped(t, s, r.Owner, visualApp, allowScope, activate, ReadPolicy{}).Open(background, readRequest(p))
			if e == nil || f != nil {
				t.Fatal("unverified FD exposed")
			}
		})
	}
}
func TestProjectionTransactionsRollbackUnknownAndOneWinner(t *testing.T) {
	for _, which := range []string{"IGNORE", "ABORT", "COMMIT"} {
		t.Run(which, func(t *testing.T) {
			s, root := fixture(t)
			r, _ := imported(t, s)
			if which == "COMMIT" {
				mustExec(t, s, `CREATE TABLE projection_parent(id INTEGER PRIMARY KEY);CREATE TABLE projection_child(id INTEGER REFERENCES projection_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER reject_projection AFTER INSERT ON custody_provider_projections BEGIN INSERT INTO projection_child VALUES(1);END;`)
			} else {
				action := which
				if which == "ABORT" {
					action += " , 'synthetic refusal'"
				}
				mustExec(t, s, "CREATE TRIGGER reject_projection BEFORE INSERT ON custody_provider_projections BEGIN SELECT RAISE("+action+");END;")
			}
			port, _ := s.Provider(r.Owner, visualApp, allowProvider)
			got, e := port.Project(background, projectionRequest(r))
			if e == nil || got.AssetID != "" {
				t.Fatal("unconfirmed projection exposed", e)
			}
			if which == "COMMIT" {
				var unknown *sqlite.CommitError
				if !errors.As(e, &unknown) {
					t.Fatal("not real commit unknown", e)
				}
			}
			if f, _, e := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{}).Open(background, ReadRequest{r.AssetID, "project", "provider-owned-project", 7, CurrentProjection}); e == nil || f != nil {
				t.Fatal("private writer transaction granted read")
			}
			s.Close()
			s, e = Open(background, root)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			if countRows(t, s, "custody_provider_projections") != 0 || countRows(t, s, "custody_holds") != 1 {
				t.Fatal("rollback lost hold or leaked row")
			}
		})
	}
	s, _ := fixture(t)
	r, _ := imported(t, s)
	port, _ := s.Provider(r.Owner, visualApp, allowProvider)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := port.Project(background, projectionRequest(r)); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if countRows(t, s, "custody_provider_projections") != 1 {
		t.Fatal("duplicate projection")
	}
}
func TestProjectionLostAckUsesOnlyExactConfirmedReadAfterRestart(t *testing.T) {
	s, root := fixture(t)
	r, _ := imported(t, s)
	port, _ := s.Provider(r.Owner, visualApp, allowProvider)
	s.afterCommit = func() error { return &sqlite.CommitError{Cause: errors.New("lost acknowledgement")} }
	got, e := port.Project(background, projectionRequest(r))
	var unknown *sqlite.CommitError
	if !errors.As(e, &unknown) || got.AssetID != r.AssetID {
		t.Fatal("lost actual durable proof", e)
	}
	same, e := port.Project(background, projectionRequest(r))
	if e != nil || same != got {
		t.Fatal("replay did not read exact proof", e)
	}
	s.Close()
	s, e = Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	f, _, e := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{}).Open(background, readRequest(got))
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
func TestExplicitProjectionUpgradeOnlyExactPreviousRegistry(t *testing.T) {
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	root := filepath.Join(parent, "old")
	os.Mkdir(root, 0700)
	os.Mkdir(filepath.Join(root, "objects"), 0700)
	db, e := sqlite.Create(background, filepath.Join(root, "custody.sqlite3"))
	if e != nil {
		t.Fatal(e)
	}
	old := append(assets.Migrations(), Migrations()[:1]...)
	if e = sqlite.Apply(background, db, "assets", old); e != nil {
		t.Fatal(e)
	}
	db.Close()
	privatefile.JSON(filepath.Join(root, "custody.json"), map[string]any{"schema_version": 1, "service": "fpl-custody"})
	if s, e := Open(background, root); e == nil {
		s.Close()
		t.Fatal("Open upgraded missing component")
	}
	probe, e := sqlite.Open(background, filepath.Join(root, "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	if e = sqlite.Check(background, probe, "assets", old); e != nil {
		t.Fatal("Open changed registry")
	}
	probe.Close()
	if e = Upgrade(background, root); e != nil {
		t.Fatal(e)
	}
	s, e := Open(background, root)
	if e != nil {
		t.Fatal(e)
	}
	if e = Upgrade(background, root); e == nil {
		t.Fatal("upgrade ignored live writer lock")
	}
	s.Close()
	if e = Upgrade(background, root); e != nil {
		t.Fatal("repeat explicit upgrade", e)
	}
}
func TestProjectionVerifierAndReadGatesDoNotHoldStoreOrTransactionLocks(t *testing.T) {
	s, _ := fixture(t)
	r, _ := imported(t, s)
	verify := func(ctx context.Context, p Projection) (ProviderReceiptState, error) {
		if _, e := s.ImportStatus(ctx, r.Owner, r.RequestID); e != nil {
			return ProviderReceiptState{}, e
		}
		return allowProvider(ctx, p)
	}
	port, _ := s.Provider(r.Owner, visualApp, verify)
	p, e := port.Project(background, projectionRequest(r))
	if e != nil {
		t.Fatal(e)
	}
	auth := func(ctx context.Context, scope ReadScope) error {
		_, e := s.ImportStatus(ctx, scope.Owner, r.RequestID)
		return e
	}
	f, _, e := scoped(t, s, r.Owner, visualApp, auth, allowActivation, ReadPolicy{}).Open(background, readRequest(p))
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
func TestProjectionReadRejectsPublicModeAndMismatchedResourceScope(t *testing.T) {
	s, _ := fixture(t)
	r, _ := imported(t, s)
	p := published(t, s, r, visualApp)
	reader := scoped(t, s, r.Owner, visualApp, allowScope, allowActivation, ReadPolicy{})
	for _, req := range []ReadRequest{{p.AssetID, p.ResourceKind, p.ResourceID, -1, p.Mode}, {p.AssetID, p.ResourceKind, p.ResourceID, p.ResourceRevision, "public"}, {p.AssetID, p.ResourceKind, "another-resource", p.ResourceRevision, p.Mode}} {
		if f, _, e := reader.Open(background, req); e == nil || f != nil {
			t.Fatal("invalid business scope read")
		}
	}
}

func TestProviderReceiptLateRefusalAndForeignScopeNeverPersist(t *testing.T) {
	s, _ := fixture(t)
	r, _ := imported(t, s)
	calls := 0
	denied := errors.New("provider receipt changed before SQL")
	port, _ := s.Provider(r.Owner, visualApp, func(ctx context.Context, p Projection) (ProviderReceiptState, error) {
		calls++
		if calls == 2 {
			return ProviderReceiptState{}, denied
		}
		return allowProvider(ctx, p)
	})
	if _, e := port.Project(background, projectionRequest(r)); !errors.Is(e, denied) || countRows(t, s, "custody_provider_projections") != 0 {
		t.Fatal("late verifier refusal persisted", e)
	}
	foreign, _ := s.Provider("other-owner", visualApp, allowProvider)
	if _, e := foreign.Project(background, projectionRequest(r)); e == nil {
		t.Fatal("foreign alias projected")
	}
}
func TestSameOldUUIDAcrossOwnersReturnsOnlyOwnOriginal(t *testing.T) {
	s, _ := fixture(t)
	r, body := imported(t, s)
	p := published(t, s, r, visualApp)
	foreign := r
	foreign.Owner = "other-owner"
	foreignBody := []byte("other owner's distinct original\n")
	foreign.SHA256 = digest(foreignBody)
	foreign.ByteSize = int64(len(foreignBody))
	foreign.RequestID = "other-owner-import"
	if _, e := s.Import(background, foreign, source(t, foreignBody)); e != nil {
		t.Fatal(e)
	}
	other := published(t, s, foreign, visualApp)
	for _, test := range []struct {
		owner string
		p     Projection
		body  []byte
	}{{r.Owner, p, body}, {foreign.Owner, other, foreignBody}} {
		f, m, e := scoped(t, s, test.owner, visualApp, allowScope, allowActivation, ReadPolicy{}).Open(background, readRequest(test.p))
		if e != nil {
			t.Fatal(e)
		}
		actual, e := io.ReadAll(f)
		f.Close()
		if e != nil || !bytes.Equal(actual, test.body) || m.Projection.Owner != test.owner {
			t.Fatal("cross-owner original", e)
		}
	}
	if countRows(t, s, "visual_assets") != 2 || countRows(t, s, "custody_holds") != 2 {
		t.Fatal("owner isolation lost")
	}
}

func TestCanonicalFutureApplicationAndProviderResourceRulesUseInjectedAuthorities(t *testing.T) {
	s, _ := fixture(t)
	r, body := imported(t, s)
	future := "dsh-future-workshop"
	req := projectionRequest(r)
	req.ResourceKind = "future.kind/页面"
	req.ResourceID = "opaque/path/☃"
	req.ResourceRevision = 9007199254740993
	denied := errors.New("not registered or available")
	verifier := func(ctx context.Context, p Projection) (ProviderReceiptState, error) {
		if p.Owner != r.Owner || p.Application != future || p.ProjectionRequest != req {
			return ProviderReceiptState{}, denied
		}
		return allowProvider(ctx, p)
	}
	unknown, _ := s.Provider(r.Owner, "unknown-application", verifier)
	if _, e := unknown.Project(background, req); !errors.Is(e, denied) {
		t.Fatal("unknown boundary ignored", e)
	}
	port, e := s.Provider(r.Owner, future, verifier)
	if e != nil {
		t.Fatal("leaf imposed product allowlist", e)
	}
	p, e := port.Project(background, req)
	if e != nil {
		t.Fatal(e)
	}
	if p.ResourceRevision != 9007199254740993 {
		t.Fatal("revision precision")
	}
	authorized := false
	active := false
	auth := func(ctx context.Context, scope ReadScope) error {
		if !authorized || scope != p.scope() {
			return denied
		}
		return nil
	}
	activation := func(ctx context.Context, actual Projection) error {
		if !active || actual != p {
			return denied
		}
		return nil
	}
	reader := scoped(t, s, r.Owner, future, auth, activation, ReadPolicy{})
	if f, _, e := reader.Open(background, readRequest(p)); !errors.Is(e, denied) || f != nil {
		t.Fatal("unclassified account source permitted", e)
	}
	authorized = true
	if f, _, e := reader.Open(background, readRequest(p)); !errors.Is(e, denied) || f != nil {
		t.Fatal("inactive account permitted", e)
	}
	active = true
	f, m, e := reader.Open(background, readRequest(p))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	actual, e := io.ReadAll(f)
	if e != nil || !bytes.Equal(actual, body) || m.Projection != p {
		t.Fatal("future scoped read", e)
	}
}

func TestZeroOrMissingPortsFailClosedWithoutConstructorAuthority(t *testing.T) {
	req := ReadRequest{AssetID: "11111111-1111-4111-8111-111111111111", ResourceKind: "opaque", ResourceID: "opaque", Mode: CurrentProjection}
	for _, reader := range []*ScopedReader{nil, {}} {
		if f, _, e := reader.Open(background, req); e == nil || f != nil {
			t.Fatal("unconfigured read gate accepted")
		}
	}
	var nilStore *Store
	if _, e := nilStore.Reader("owner", visualApp, allowScope, allowActivation, ReadPolicy{}); e == nil {
		t.Fatal("nil store accepted")
	}
	if _, e := nilStore.Provider("owner", visualApp, allowProvider); e == nil {
		t.Fatal("nil store accepted")
	}
	for _, port := range []*ProviderProjector{nil, {}} {
		if _, e := port.Project(background, ProjectionRequest{}); e == nil {
			t.Fatal("unconfigured provider accepted")
		}
	}
}
