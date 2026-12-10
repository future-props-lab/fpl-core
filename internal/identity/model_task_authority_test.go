package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type modelAuthorityFixture struct {
	s                                                  *Store
	root, owner, other                                 string
	app                                                Application
	core, appBrowser, plugin                           Session
	coreCredentials, appCredentials, pluginCredentials Credentials
}

func modelAuthority(t *testing.T) modelAuthorityFixture {
	t.Helper()
	s, root := testStore(t)
	s.now = func() time.Time { return time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	for _, id := range []string{"model-owner-a", "model-owner-b"} {
		if err := insertUser(ctx, s.db, id, id, "Synthetic model owner", "synthetic", "user", false); err != nil {
			t.Fatal(err)
		}
	}
	registration, err := s.Register(ctx, Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:19364", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Grant(ctx, "model-owner-a", registration.ID); err != nil {
		t.Fatal(err)
	}
	core, err := s.Issue(ctx, "model-owner-a", "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	app, err := s.Issue(ctx, "model-owner-a", registration.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := s.DelegateApplication(ctx, registration.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	coreSession, err := s.Session(ctx, core.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	appSession, err := s.Session(ctx, app.Token, registration.ID)
	if err != nil {
		t.Fatal(err)
	}
	pluginSession, err := s.Session(ctx, plugin.Token, registration.ID)
	if err != nil {
		t.Fatal(err)
	}
	return modelAuthorityFixture{s: s, root: root, owner: "model-owner-a", other: "model-owner-b", app: registration.Application, core: coreSession, appBrowser: appSession, plugin: pluginSession, coreCredentials: core, appCredentials: app, pluginCredentials: plugin}
}
func modelID(t *testing.T, session Session) string {
	t.Helper()
	id, err := ModelTaskCredential(session)
	if err != nil {
		t.Fatal("fixture model reference", err)
	}
	return id
}
func assertModelDenied(t *testing.T, s *Store, owner, id string) {
	t.Helper()
	handled, err := s.AuthorizeModelTaskCredential(context.Background(), owner, id)
	if !handled || err == nil {
		t.Fatal("model authority unexpectedly accepted", handled, err)
	}
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 401 {
		t.Fatal("unexpected identity denial", err)
	}
}
func encodeModelBinding(t *testing.T, b modelTaskSessionBinding) string {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return modelTaskCredentialPrefix + base64.RawURLEncoding.EncodeToString(raw)
}
func TestModelTaskCredentialRetainsBrowserPluginProvenanceWithoutSecretsOrGovernance(t *testing.T) {
	f := modelAuthority(t)
	ctx := context.Background()
	for _, session := range []Session{f.core, f.appBrowser, f.plugin} {
		id := modelID(t, session)
		if again := modelID(t, session); again != id {
			t.Fatal("same source reference unstable")
		}
		binding, err := parseModelTaskCredential(id)
		if err != nil || binding.Owner != f.owner || binding.Audience != session.Audience || binding.Kind != session.Kind || binding.Digest != session.Digest {
			t.Fatal("source labels not preserved", err)
		}
		raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, modelTaskCredentialPrefix))
		for _, secret := range []string{f.coreCredentials.Token, f.coreCredentials.CSRF, f.appCredentials.Token, f.appCredentials.CSRF, f.pluginCredentials.Token, f.pluginCredentials.CSRF} {
			if bytes.Contains(raw, []byte(secret)) || strings.Contains(id, secret) {
				t.Fatal("plaintext session or CSRF persisted")
			}
		}
		var fields map[string]json.RawMessage
		json.Unmarshal(raw, &fields)
		if len(fields) != 5 {
			t.Fatal("unexpected persisted source fields")
		}
		handled, err := f.s.AuthorizeModelTaskCredential(ctx, f.owner, id)
		if !handled || err != nil {
			t.Fatal("ordinary user model source rejected", err)
		}
		assertModelDenied(t, f.s, f.other, id)
	}
	if err := f.s.RequireApplicationBrowser(ctx, f.plugin); err == nil {
		t.Fatal("model verifier promoted plugin to browser")
	}
	if err := f.s.RequireLocalAdministrator(ctx, f.core, false); err == nil {
		t.Fatal("model verifier elevated ordinary user")
	}
	var kind, role string
	f.s.db.QueryRow("SELECT kind FROM identity_go_session_kind WHERE session_digest=?", f.plugin.Digest).Scan(&kind)
	f.s.db.QueryRow("SELECT platform_role FROM users WHERE id=?", f.owner).Scan(&role)
	if kind != "plugin" || role != "user" {
		t.Fatal("model authorization mutated privileges")
	}
	var passwordProofs int
	f.s.db.QueryRow("SELECT count(*) FROM identity_go_reauthentication").Scan(&passwordProofs)
	if passwordProofs != 0 {
		t.Fatal("ordinary models minted governance password proof")
	}
}
func TestModelTaskCredentialFreshSessionGrantAccountAndKindChecks(t *testing.T) {
	for _, which := range []string{"logout", "expire", "grant", "kind", "missing-kind", "unclassified", "owner", "audience", "disabled", "password-change", "unpaired"} {
		t.Run(which, func(t *testing.T) {
			f := modelAuthority(t)
			id := modelID(t, f.appBrowser)
			ctx := context.Background()
			switch which {
			case "logout":
				f.s.Revoke(ctx, f.appCredentials.Token)
			case "expire":
				f.s.db.Exec("UPDATE account_session SET expires=? WHERE digest=?", f.s.now().Unix(), f.appBrowser.Digest)
			case "grant":
				f.s.db.Exec("DELETE FROM account_application WHERE account_id=? AND application_id=?", f.owner, f.app.ID)
			case "kind":
				f.s.db.Exec("UPDATE identity_go_session_kind SET kind='plugin' WHERE session_digest=?", f.appBrowser.Digest)
			case "missing-kind":
				f.s.db.Exec("DELETE FROM identity_go_session_kind WHERE session_digest=?", f.appBrowser.Digest)
			case "unclassified":
				f.s.db.Exec("UPDATE identity_go_session_kind SET kind='unclassified' WHERE session_digest=?", f.appBrowser.Digest)
			case "owner":
				f.s.db.Exec("UPDATE account_session SET account_id=? WHERE digest=?", f.other, f.appBrowser.Digest)
			case "audience":
				f.s.db.Exec("UPDATE account_session SET audience='another-app' WHERE digest=?", f.appBrowser.Digest)
			case "disabled":
				f.s.db.Exec("UPDATE users SET status='disabled' WHERE id=?", f.owner)
			case "password-change":
				f.s.db.Exec("UPDATE users SET must_change_password=1 WHERE id=?", f.owner)
			case "unpaired":
				if err := f.s.RemoveApplication(ctx, f.app.ID); err != nil {
					t.Fatal(err)
				}
			}
			assertModelDenied(t, f.s, f.owner, id)
		})
	}
}
func TestModelTaskCredentialCannotRelabelOwnerAudiencePluginOrRawDigest(t *testing.T) {
	f := modelAuthority(t)
	valid := modelID(t, f.plugin)
	b, err := parseModelTaskCredential(valid)
	if err != nil {
		t.Fatal(err)
	}
	for _, which := range []string{"owner", "audience", "kind", "digest"} {
		t.Run(which, func(t *testing.T) {
			changed := b
			switch which {
			case "owner":
				changed.Owner = f.other
			case "audience":
				changed.Audience = "core"
			case "kind":
				changed.Kind = "browser"
			case "digest":
				changed.Digest = strings.Repeat("a", 64)
			}
			assertModelDenied(t, f.s, changed.Owner, encodeModelBinding(t, changed))
		})
	}
	if _, err = ModelTaskCredential(Session{Kind: "unclassified", AccountID: f.owner, Audience: f.app.ID, Digest: f.plugin.Digest, Expires: f.plugin.Expires}); err == nil {
		t.Fatal("unclassified source guessed identity")
	}
	authorize := f.s.ModelTaskAuthorizer(nil)
	for _, raw := range []string{f.pluginCredentials.Token, f.plugin.Digest, "", "unknown:v1:value"} {
		if err = authorize(context.Background(), f.owner, raw); err == nil {
			t.Fatal("unknown/raw reference authorized")
		}
	}
}
func TestModelTaskMalformedOwnedNamespaceNeverFallsThrough(t *testing.T) {
	f := modelAuthority(t)
	id := modelID(t, f.core)
	payload := strings.TrimPrefix(id, modelTaskCredentialPrefix)
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	cases := []string{modelTaskCredentialFamily, modelTaskCredentialFamily + "v2:" + payload, modelTaskCredentialPrefix + "%%%%", modelTaskCredentialPrefix + payload + "=", modelTaskCredentialPrefix + payload + "\n", modelTaskCredentialPrefix + base64.RawURLEncoding.EncodeToString(append(raw, []byte(" {}")...)), modelTaskCredentialPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"version":1,"version":1,"digest":"`+f.core.Digest+`","owner":"`+f.owner+`","audience":"core","kind":"browser"}`)), modelTaskCredentialPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"version":1,"digest":"`+f.core.Digest+`","owner":"`+f.owner+`","audience":"core","kind":"browser","csrf":"never-accepted"}`)), modelTaskCredentialPrefix + strings.Repeat("a", modelTaskCredentialLimit)}
	calls := 0
	authorize := f.s.ModelTaskAuthorizer(func(context.Context, string, string) error { calls++; return nil })
	for _, bad := range cases {
		handled, err := f.s.AuthorizeModelTaskCredential(context.Background(), f.owner, bad)
		if !handled || err == nil {
			t.Fatal("bad owned ID not denied", handled, err)
		}
		if err = authorize(context.Background(), f.owner, bad); err == nil {
			t.Fatal("owned failure reached permissive fallback")
		}
	}
	if calls != 0 {
		t.Fatal("owned ID fell through")
	}
}
func TestModelTaskPublicSessionAndExecutionCannotProvideInternalCredential(t *testing.T) {
	f := modelAuthority(t)
	id := modelID(t, f.core)
	public, _ := json.Marshal(f.core)
	var restored Session
	if json.Unmarshal(public, &restored) != nil {
		t.Fatal("fixture session JSON")
	}
	if restored.Digest != "" {
		t.Fatal("public Session supplied private digest")
	}
	if _, err := ModelTaskCredential(restored); err == nil {
		t.Fatal("public Session minted task reference")
	}
	request := httptest.NewRequest("POST", "http://127.0.0.1/rpc", strings.NewReader(`{"request_id":"public","application_id":"core","go_credential_id":"`+id+`"}`))
	if _, err := jsonio.Decode[protocol.Execution](httptest.NewRecorder(), request, 4096); err == nil {
		t.Fatal("typed public Execution accepted credential ID")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	tasks, err := taskstore.Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer tasks.Close()
	r := protocol.Execution{RequestID: "nested-injection", ApplicationID: "core", SessionID: "conversation", Kind: "model", Parameters: map[string]any{"go_credential_id": id, "credential_id": id}}
	task, _, err := tasks.AdmitResolved(context.Background(), r, r, json.RawMessage(`{"kind":"openai"}`))
	if err != nil || task.CredentialID != "" {
		t.Fatal("public parameters replaced server context", err)
	}
	r.RequestID = "server-context"
	r.Parameters = map[string]any{"safe": "value"}
	task, _, err = tasks.AdmitResolved(taskstore.WithCredential(context.Background(), id), r, r, json.RawMessage(`{"kind":"openai"}`))
	if err != nil || task.CredentialID != id {
		t.Fatal("server source reference not bound", err)
	}
	out, _ := json.Marshal(task.Public())
	if bytes.Contains(out, []byte(id)) || bytes.Contains(out, []byte(f.core.Digest)) {
		t.Fatal("internal session reference escaped public task")
	}
}
func TestModelTaskAuthorizerPreservesRealManagementKeyFallbackAndRevocation(t *testing.T) {
	keys, session, _ := keyFixture(t)
	ctx := context.Background()
	key, _, err := keys.Create(ctx, session, "Model fallback", []string{"studio:write"}, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	authorize := keys.Store.ModelTaskAuthorizer(keys.AuthorizeTask)
	readOnly, _, err := keys.Create(ctx, session, "Read-only fallback", []string{"studio:read"}, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = authorize(ctx, session.AccountID, readOnly.ID); err == nil {
		t.Fatal("fallback elevated read-only key")
	}
	handled, err := keys.Store.AuthorizeModelTaskCredential(ctx, session.AccountID, key.ID)
	if handled || err != nil {
		t.Fatal("management key namespace stolen")
	}
	if err = authorize(ctx, session.AccountID, key.ID); err != nil {
		t.Fatal("management key fallback changed", err)
	}
	if err = authorize(ctx, "foreign-owner", key.ID); err == nil {
		t.Fatal("foreign management key authorized")
	}
	if _, err = keys.Change(ctx, session, key.ID, "revoke", 0, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err = authorize(ctx, session.AccountID, key.ID); err == nil {
		t.Fatal("revoked key fallback authorized")
	}
	if err = authorize(ctx, session.AccountID, "unknown:v1:payload"); err == nil {
		t.Fatal("unknown prefix authorized as key")
	}
}
func TestModelTaskReferenceSurvivesReopenButSourceRevocationWins(t *testing.T) {
	f := modelAuthority(t)
	ctx := context.Background()
	id := modelID(t, f.plugin)
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if handled, err := reopened.AuthorizeModelTaskCredential(ctx, f.owner, id); !handled || err != nil {
		t.Fatal("persistent reference lost live provenance", err)
	}
	if err = reopened.Revoke(ctx, f.pluginCredentials.Token); err != nil {
		t.Fatal(err)
	}
	assertModelDenied(t, reopened, f.owner, id)
}
func TestModelTaskMalformedSessionContextAndDatabaseFailureDeny(t *testing.T) {
	f := modelAuthority(t)
	for _, change := range []func(*Session){func(s *Session) { s.Digest = "" }, func(s *Session) { s.Digest = strings.ToUpper(s.Digest) }, func(s *Session) { s.AccountID = "" }, func(s *Session) { s.Audience = "../core" }, func(s *Session) { s.Kind = "unclassified" }, func(s *Session) { s.MustChangePassword = true }, func(s *Session) { s.Expires = 0 }} {
		session := f.core
		change(&session)
		if _, err := ModelTaskCredential(session); err == nil {
			t.Fatal("malformed source minted internal ID")
		}
	}
	id := modelID(t, f.core)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	handled, err := f.s.AuthorizeModelTaskCredential(ctx, f.owner, id)
	if !handled || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled fresh check acknowledged", handled, err)
	}
	f.s.db.Close()
	handled, err = f.s.AuthorizeModelTaskCredential(context.Background(), f.owner, id)
	if !handled || err == nil {
		t.Fatal("database failure authorized")
	}
}
func TestModelTaskFreshVerifierAfterCommittedRevocationRejectsConcurrentChecks(t *testing.T) {
	f := modelAuthority(t)
	id := modelID(t, f.plugin)
	if err := f.s.Revoke(context.Background(), f.pluginCredentials.Token); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			handled, err := f.s.AuthorizeModelTaskCredential(context.Background(), f.owner, id)
			if !handled || err == nil {
				t.Error("committed revocation escaped fresh check")
			}
		})
	}
	wg.Wait()
}

func TestModelTaskPluginUsesIndependentOriginalSessionAndAppRevocationDoesNotRevokeCore(t *testing.T) {
	f := modelAuthority(t)
	ctx := context.Background()
	pluginID, appID, coreID := modelID(t, f.plugin), modelID(t, f.appBrowser), modelID(t, f.core)
	if err := f.s.Revoke(ctx, f.appCredentials.Token); err != nil {
		t.Fatal(err)
	}
	assertModelDenied(t, f.s, f.owner, appID)
	if handled, err := f.s.AuthorizeModelTaskCredential(ctx, f.owner, pluginID); !handled || err != nil {
		t.Fatal("plugin borrowed parent browser lifetime", err)
	}
	if err := f.s.RevokeApplication(ctx, f.owner, f.app.ID); err != nil {
		t.Fatal(err)
	}
	assertModelDenied(t, f.s, f.owner, pluginID)
	if handled, err := f.s.AuthorizeModelTaskCredential(ctx, f.owner, coreID); !handled || err != nil {
		t.Fatal("app revocation broadened to Core source", err)
	}
}

func TestModelTaskCoreSourceRechecksPasswordFlagWithoutUsingGovernance(t *testing.T) {
	f := modelAuthority(t)
	id := modelID(t, f.core)
	if _, err := f.s.db.Exec("UPDATE users SET must_change_password=1 WHERE id=?", f.owner); err != nil {
		t.Fatal(err)
	}
	current, err := f.s.Session(context.Background(), f.coreCredentials.Token, "core")
	if err != nil || !current.MustChangePassword {
		t.Fatal("fixture Core password-change session", err)
	}
	assertModelDenied(t, f.s, f.owner, id)
}
