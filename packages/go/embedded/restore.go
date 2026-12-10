package embedded

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

const handoverFile = "published-handover.json"

type sourceHandover struct {
	Version                                                                                 int
	State, Instance, Application, Account, SourceKeyDomain, TargetKeyDomain, ProviderSHA256 string
	Original, Publication                                                                   protocol.SourcePublication
	Tasks                                                                                   taskstore.WorkspaceImportReceipt
	Integrations                                                                            integrationstorage.WorkspaceReceipt
	Originals                                                                               sourceoriginals.IndependentReceipt
	SourceAccessKey, Proof                                                                  string
	AccountSnapshotSHA256                                                                   string `json:"AccountSnapshotSHA256,omitempty"`
}

func handoverHash(raw []byte) string       { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func handoverBody(p sourceHandover) []byte { p.Proof = ""; raw, _ := json.Marshal(p); return raw }
func targetProfile(c apphost.EmbeddedConfig, account string) string {
	return filepath.Join(c.Root, "accounts", handoverHash([]byte(account)))
}
func sourceProviderFile(application string) string {
	if application == "dsh-visual-workshop" {
		return "visual-source-publication.json"
	}
	return "application-source-publication.json"
}
func grantFor(w workspace) protocol.InstallationGrant {
	v := w.Application
	return protocol.InstallationGrant{Version: 1, Origin: v.CoreOrigin, AccountID: v.AccountID, ApplicationOrigin: v.Application.Origin, Client: &protocol.InstallationClient{ID: v.Application.ID, Origin: v.Application.Origin, Callback: v.Application.Callback, Token: v.ClientToken}, Bridge: v.Bridge}
}

// ImportPublished builds an independent Core component under the existing app
// root. It never initializes/replaces business data or stops the shared source.
// Failure retains its unpublished stage for diagnosis; no external task runs.
func (Provider) ImportPublished(ctx context.Context, c apphost.EmbeddedConfig, location apphost.EmbeddedSourceConfig) (out apphost.EmbeddedSourceGrant, resultErr error) {
	if err := validate(c); err != nil {
		return out, err
	}
	if location.ApplicationID != c.ApplicationID || filepath.Join(location.ApplicationRoot, "core") != c.Root || location.CoreRoot == c.Root {
		return out, sourceConflict()
	}
	if _, e := os.Lstat(c.Root); e == nil {
		restored, e := (Provider{}).VerifyPublished(ctx, c)
		if e != nil {
			return out, e
		}
		// Reusing a Core before the Host switch intent exists must still match
		// the current source. Committed normal startup never imports again.
		current, e := CapturePublishedSource(ctx, PublishedSourceConfig(location))
		if e != nil {
			return out, e
		}
		defer current.Close()
		w, e := read(c)
		if e != nil {
			return out, e
		}
		prior, e := verifyHandover(ctx, c, w)
		if e != nil {
			return out, e
		}
		if current.proof != prior.Original || current.tasks.Summary().SHA256 != prior.Tasks.SourceSHA256 || current.integrations.Summary().SHA256 != prior.Integrations.SourceSHA256 {
			return out, sourceConflict()
		}
		if prior.AccountSnapshotSHA256 != "" && current.account.SHA256() != prior.AccountSnapshotSHA256 {
			return out, sourceConflict()
		}
		if e = current.Check(ctx); e != nil {
			return out, e
		}
		return restored, nil
	} else if !os.IsNotExist(e) {
		return out, e
	}
	source, e := CapturePublishedSource(ctx, PublishedSourceConfig(location))
	if e != nil {
		return out, e
	}
	defer source.Close()
	stage, e := os.MkdirTemp(location.ApplicationRoot, ".embedded-source-stage-*")
	if e != nil {
		return out, e
	}
	stage, e = filepath.EvalSymlinks(stage)
	if e != nil {
		return out, e
	}
	defer func() {
		if resultErr != nil {
			resultErr = fmt.Errorf("原账号交接未发布，保留未发布阶段目录供核对: %w", resultErr)
		}
	}()
	target := c
	target.Root = stage
	for _, name := range []string{"identity", "accounts", "provisioning", "originals"} {
		if e = os.Mkdir(filepath.Join(stage, name), 0700); e != nil {
			return out, e
		}
	}
	accounts, e := identity.InitializeFromWorkspaceAccount(ctx, filepath.Join(stage, "identity"), source.account)
	if e != nil {
		return out, e
	}
	defer func() {
		if accounts != nil {
			accounts.Close()
		}
	}()
	a, e := accounts.Account(ctx, source.proof.AccountID)
	if e != nil || a.Legacy || !a.Active || a.MustChangePassword {
		return out, sourceConflict()
	}
	profiles, e := tenants.New(stage)
	if e != nil {
		return out, e
	}
	defer profiles.Close()
	if e = profiles.Prepare(ctx, a); e != nil {
		return out, e
	}
	profile := targetProfile(target, a.ID)
	cipher, e := secrets.Load(filepath.Join(profile, "access"))
	if e != nil {
		return out, e
	}
	domain, e := cipher.SourceImportDomain()
	if e != nil {
		return out, e
	}
	oldDomain, e := source.cipher.SourceImportDomain()
	if e != nil || domain == oldDomain {
		return out, sourceConflict()
	}
	store, e := taskstore.Open(ctx, filepath.Join(profile, "state"))
	if e != nil {
		return out, e
	}
	accountSHA := handoverHash([]byte(a.ID))
	publicationSHA := handoverHash(mustJSON(source.proof))
	tasks, e := store.ImportWorkspace(ctx, source.tasks, taskstore.WorkspaceImportBinding{AccountSHA256: accountSHA, PublicationSHA256: publicationSHA, TargetKeyDomain: domain}, func(id string, raw json.RawMessage) (json.RawMessage, error) {
		return catalog.RekeyWorkspaceConfig(id, raw, source.cipher, cipher)
	})
	if e == nil {
		_, e = (catalog.Catalog{Store: store, Cipher: cipher}).View(ctx)
	}
	closeErr := store.Close()
	if e != nil {
		return out, fmt.Errorf("原任务配置交接: %w", e)
	}
	if closeErr != nil {
		return out, closeErr
	}
	integrations, e := integrationstorage.Open(ctx, filepath.Join(profile, "integrations"))
	if e != nil {
		return out, e
	}
	integrationReceipt, e := integrations.ImportWorkspace(ctx, source.integrations, source.cipher, cipher, handoverHash([]byte(publicationSHA+":"+domain)))
	closeErr = integrations.Close()
	if e != nil {
		return out, e
	}
	if closeErr != nil {
		return out, closeErr
	}
	// Every original travels through the already published source's public SDK.
	originalSource, e := source.installation.OriginalSource(ctx)
	if e != nil {
		return out, e
	}
	originals, e := sourceoriginals.PreserveIndependent(ctx, filepath.Join(stage, "originals"), source.provider, hex.EncodeToString(source.providerSHA[:]), originalSource, source.Check)
	if e != nil {
		return out, e
	}
	for _, name := range []string{"peers", "credentials"} {
		p := filepath.Join(stage, "identity", name)
		if e = os.Mkdir(p, 0700); e != nil {
			return out, e
		}
		if _, e = secrets.Initialize(p); e != nil {
			return out, e
		}
	}
	w := workspace{Version: 1, Instance: rand.Text(), Application: identity.LocalDesktopApplication{AccountID: a.ID, CoreOrigin: c.Origin, Application: identity.Application{ID: c.ApplicationID, Origin: c.Origin, Callback: "/apps/auth/callback"}, ClientToken: rand.Text() + rand.Text(), Bridge: protocol.InstallationBridge{ID: uuid.NewString(), Name: "本机账号", Token: rand.Text() + rand.Text()}}}
	if e = codeagents.Initialize(stage, w.Instance); e != nil {
		return out, e
	}
	grant, e := accounts.ConfigureLocal(ctx, w.Application)
	if e != nil {
		return out, e
	}
	proof := source.proof
	proof.CoreInstance = w.Instance
	proof.CoreOrigin = c.Origin
	proof.ApplicationOrigin = c.Origin
	oldKey, e := privatefile.Read(source.keyPath, 128)
	if e != nil {
		return out, e
	}
	wrapped, e := cipher.Encrypt(string(oldKey))
	if e != nil {
		return out, e
	}
	receipt := sourceHandover{Version: 1, State: "published", Instance: w.Instance, Application: c.ApplicationID, Account: a.ID, SourceKeyDomain: oldDomain, TargetKeyDomain: domain, ProviderSHA256: hex.EncodeToString(source.providerSHA[:]), Original: source.proof, Publication: proof, Tasks: tasks, Integrations: integrationReceipt, Originals: originals, SourceAccessKey: wrapped, AccountSnapshotSHA256: source.account.SHA256()}
	receipt.Proof, e = cipher.Encrypt("FPL-PUBLISHED-HANDOVER-v1:" + handoverHash(handoverBody(receipt)))
	if e != nil {
		return out, e
	}
	raw := append(mustJSON(receipt), '\n')
	w.SourceHandoverSHA256 = handoverHash(raw)
	if e = privatefile.Write(filepath.Join(stage, handoverFile), raw); e != nil {
		return out, e
	}
	if e = privatefile.Write(filepath.Join(stage, "original-provider.json"), source.providerRaw); e != nil {
		return out, e
	}
	if e = privatefile.JSON(filepath.Join(stage, "embedded-workspace.json"), w); e != nil {
		return out, e
	}
	if e = source.Check(ctx); e != nil {
		return out, e
	}
	if e = accounts.Close(); e != nil {
		return out, e
	}
	accounts = nil
	if _, e = verifyHandover(ctx, target, w); e != nil {
		return out, e
	}
	if e = source.Check(ctx); e != nil {
		return out, e
	}
	if e = privatefile.PublishDirectory(stage, c.Root); e != nil {
		return out, e
	}
	return apphost.EmbeddedSourceGrant{Grant: grant, Original: source.proof, Publication: proof, ReceiptSHA256: w.SourceHandoverSHA256}, nil
}
func mustJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }

func (Provider) VerifyPublished(ctx context.Context, c apphost.EmbeddedConfig) (apphost.EmbeddedSourceGrant, error) {
	w, e := read(c)
	if e != nil {
		return apphost.EmbeddedSourceGrant{}, e
	}
	p, e := verifyHandover(ctx, c, w)
	if e != nil {
		return apphost.EmbeddedSourceGrant{}, e
	}
	return apphost.EmbeddedSourceGrant{Grant: grantFor(w), Original: p.Original, Publication: p.Publication, ReceiptSHA256: w.SourceHandoverSHA256}, nil
}
func verifyHandover(ctx context.Context, c apphost.EmbeddedConfig, w workspace) (*sourceHandover, error) {
	raw, e := privatefile.Read(filepath.Join(c.Root, handoverFile), 128<<10)
	if e != nil {
		return nil, e
	}
	var p sourceHandover
	if w.SourceHandoverSHA256 == "" || handoverHash(raw) != w.SourceHandoverSHA256 || json.Unmarshal(raw, &p) != nil || p.Version != 1 || p.State != "published" || p.Instance != w.Instance || p.Application != c.ApplicationID || p.Account != w.Application.AccountID || p.Publication.ApplicationID != c.ApplicationID || p.Publication.AccountID != p.Account || p.Publication.CoreInstance != w.Instance || p.Publication.CoreOrigin != c.Origin || p.Publication.ApplicationOrigin != c.Origin || p.ProviderSHA256 != p.Original.ProviderSHA256 || p.Publication.ProviderSHA256 != p.ProviderSHA256 {
		return nil, sourceConflict()
	}
	profile := targetProfile(c, p.Account)
	cipher, e := secrets.Load(filepath.Join(profile, "access"))
	if e != nil {
		return nil, e
	}
	domain, e := cipher.SourceImportDomain()
	if e != nil || domain != p.TargetKeyDomain || domain == p.SourceKeyDomain {
		return nil, sourceConflict()
	}
	plain, e := cipher.Decrypt(p.Proof)
	if e != nil || plain != "FPL-PUBLISHED-HANDOVER-v1:"+handoverHash(handoverBody(p)) {
		return nil, sourceConflict()
	}
	oldKey, e := cipher.Decrypt(p.SourceAccessKey)
	if e != nil {
		return nil, e
	}
	oldCipher, e := secrets.DecodeKey(oldKey)
	if e != nil {
		return nil, e
	}
	oldDomain, e := oldCipher.SourceImportDomain()
	if e != nil || oldDomain != p.SourceKeyDomain {
		return nil, sourceConflict()
	}
	raw, e = privatefile.Read(filepath.Join(c.Root, "original-provider.json"), 64<<20)
	if e != nil || handoverHash(raw) != p.ProviderSHA256 {
		return nil, sourceConflict()
	}
	// These witnesses remain immutable even when model settings and current
	// integration rows are independently edited after activation.
	raw, e = privatefile.Read(filepath.Join(profile, "state/.workspace-handover-v1.json"), 256<<20)
	if e != nil || handoverHash(raw) != p.Tasks.PlanSHA256 {
		return nil, sourceConflict()
	}
	if e = integrationstorage.VerifyWorkspaceArchive(ctx, filepath.Join(profile, "integrations"), p.Integrations.PlanSHA256); e != nil {
		return nil, e
	}
	if _, e = sourceoriginals.OpenIndependent(ctx, filepath.Join(c.Root, "originals"), p.Originals.IndexSHA256, p.Account, p.Application, p.ProviderSHA256, func(ctx context.Context) error { return ctx.Err() }); e != nil {
		return nil, e
	}
	return &p, nil
}
func handoverFresh(c apphost.EmbeddedConfig, w workspace, p sourceHandover) func(context.Context) error {
	return func(ctx context.Context) error {
		raw, e := privatefile.Read(filepath.Join(c.Root, handoverFile), 128<<10)
		if e != nil || handoverHash(raw) != w.SourceHandoverSHA256 {
			return sourceConflict()
		}
		raw, e = privatefile.Read(filepath.Join(c.Root, "original-provider.json"), 64<<20)
		if e != nil || handoverHash(raw) != p.ProviderSHA256 {
			return sourceConflict()
		}
		return ctx.Err()
	}
}
func installHandover(ctx context.Context, mux *http.ServeMux, api httpapi.Identity, c apphost.EmbeddedConfig, w workspace, p sourceHandover) error {
	fresh := handoverFresh(c, w, p)
	service, e := sourceoriginals.OpenIndependent(ctx, filepath.Join(c.Root, "originals"), p.Originals.IndexSHA256, p.Account, p.Application, p.ProviderSHA256, fresh)
	if e != nil {
		return e
	}
	(httpapi.SourceOriginals{Identity: api, Service: service}).Install(mux)
	mux.HandleFunc("POST /v1/applications/{application}/source-publication", func(rw http.ResponseWriter, r *http.Request) {
		fail := func(e error) { fault.Write(rw, e) }
		app := r.PathValue("application")
		if app != p.Application {
			fail(sourceConflict())
			return
		}
		credentials := strings.Fields(r.Header.Get("Authorization"))
		if len(credentials) != 2 || !strings.EqualFold(credentials[0], "Bearer") {
			fail(sourceConflict())
			return
		}
		if _, e := api.Store.Client(r.Context(), app, credentials[1]); e != nil {
			fail(e)
			return
		}
		q, e := jsonio.Decode[struct {
			Bridge   string `json:"bridge_token"`
			Provider string `json:"provider_sha256"`
		}](rw, r, 16<<10)
		if e != nil {
			fail(e)
			return
		}
		if q.Provider != p.ProviderSHA256 {
			fail(sourceConflict())
			return
		}
		if _, e = api.Store.VerifyInstallation(r.Context(), protocol.InstallationProof{AccountID: p.Account, ApplicationID: app, ApplicationOrigin: c.Origin, BridgeToken: q.Bridge}); e != nil {
			fail(e)
			return
		}
		if e = fresh(r.Context()); e != nil {
			fail(e)
			return
		}
		jsonio.Write(rw, 200, p.Publication)
	})
	return nil
}
func handoverAdmitRPC(ctx context.Context, account, application, method string) error {
	for _, prefix := range []string{"assistant.", "code-agents."} {
		if strings.HasPrefix(method, prefix) {
			return fault.New(409, "source_scope_pending", "此公共历史尚未迁入，原始记录继续保留")
		}
	}
	return ctx.Err()
}
func handoverBoundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/amadeus") || strings.HasPrefix(r.URL.Path, "/v1/assistant") || strings.HasPrefix(r.URL.Path, "/v1/code-agents") {
			fault.Write(w, fault.New(409, "source_scope_pending", "此公共历史尚未迁入，原始记录继续保留"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
