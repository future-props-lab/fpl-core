package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type sourceOriginalFixture struct {
	identity        Identity
	custody         *custody.Store
	service         sourceoriginals.Service
	app             identity.Registration
	account         identity.Account
	browser, plugin identity.Credentials
	request         custody.ImportRequest
	body            []byte
	gate            atomic.Bool
}

func sourceOriginalHash(raw []byte) string { v := sha256.Sum256(raw); return hex.EncodeToString(v[:]) }

func newSourceOriginalFixture(t *testing.T) *sourceOriginalFixture {
	t.Helper()
	ctx := context.Background()
	i, _ := identityFixture(t)
	account, err := i.Store.Create(ctx, "source-original-user", "Synthetic ordinary reader", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	app, err := i.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:19388", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Store.Grant(ctx, account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := i.Store.Issue(ctx, account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := i.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := custody.Initialize(ctx, filepath.Join(parent, "custody"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	img := image.NewRGBA(image.Rect(0, 0, 640, 640))
	random := rand.New(rand.NewSource(11))
	for p := 0; p < len(img.Pix); p += 4 {
		random.Read(img.Pix[p : p+3])
		img.Pix[p+3] = 255
	}
	var encoded bytes.Buffer
	if err = png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	body := encoded.Bytes()
	if len(body) <= 1<<20 {
		t.Fatal("fixture must exercise a >1MiB original")
	}
	placement, history := []byte(`{"project_id":"historical-only","private":"not returned"}`), []byte("synthetic history only")
	r := custody.ImportRequest{Owner: "source-legacy-owner", RequestID: uuid.NewString(), AssetID: uuid.NewString(), Filename: "中文原图.png", MIME: "application/octet-stream", SHA256: sourceOriginalHash(body), ByteSize: int64(len(body)), MaxBytes: 4 << 20, Disposition: custody.Quarantined, RawPlacement: placement, RawHistory: history, Source: custody.SourceEvidence{Revision: strings.Repeat("a", 40), ManifestSHA256: sourceOriginalHash([]byte("manifest")), IdentitySHA256: sourceOriginalHash([]byte("identity")), AssetsSHA256: sourceOriginalHash([]byte("assets")), AssetRowSHA256: sourceOriginalHash([]byte("row")), PlacementSHA256: sourceOriginalHash(placement), HistorySHA256: sourceOriginalHash(history)}}
	source, err := os.CreateTemp(parent, "synthetic-original-")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err = source.Write(body); err != nil {
		t.Fatal(err)
	}
	if receipt, err := store.ImportQuarantined(ctx, r, source); err != nil || receipt.State != "committed" {
		t.Fatal(receipt, err)
	}
	if _, err = store.ValidateOriginal(ctx, r.Owner, r.AssetID, r.MaxBytes, func(context.Context, custody.Alias) error { return nil }); err != nil {
		t.Fatal(err)
	}
	projection := custody.ProjectionRequest{AssetID: r.AssetID, ResourceKind: "source-imported-original", ResourceID: r.AssetID, ResourceRevision: 0, Mode: custody.HistoricalProjection, Source: r.Source, ProviderReceiptSHA256: sourceOriginalHash([]byte("verified synthetic provider receipt")), PlanSHA256: sourceOriginalHash([]byte("verified synthetic plan"))}
	port, err := store.Provider(r.Owner, app.ID, func(ctx context.Context, p custody.Projection) (custody.ProviderReceiptState, error) {
		receipt, e := store.ImportStatus(ctx, r.Owner, r.RequestID)
		if e != nil {
			return custody.ProviderReceiptState{}, e
		}
		if receipt.State != "committed" || p.ProjectionRequest != projection || p.Owner != r.Owner || p.Application != app.ID {
			return custody.ProviderReceiptState{}, fault.New(403, "forbidden", "synthetic provider proof mismatch")
		}
		return custody.ProviderReceiptState{State: "committed"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = port.Project(ctx, projection); err != nil {
		t.Fatal(err)
	}
	f := &sourceOriginalFixture{identity: i, custody: store, app: app, account: account, browser: browser, plugin: plugin, request: r, body: body}
	f.gate.Store(true)
	f.service = sourceoriginals.Service{MaxBytes: 4 << 20, OpenReader: func(ctx context.Context, scope sourceoriginals.Scope) (*custody.ScopedReader, error) {
		// Only this synthetic verified mapping connects canonical identity to a
		// different historical owner. HTTP can select neither value.
		owner := "foreign-source-owner"
		if scope.AccountID == account.ID {
			owner = r.Owner
		}
		gate := func(ctx context.Context, p custody.Projection) error {
			if err := scope.Authorize(ctx); err != nil {
				return err
			}
			if !f.gate.Load() {
				return fault.New(403, "component_unavailable", "synthetic import component is not active")
			}
			if p.Owner != owner || p.Application != scope.Application || p.ProjectionRequest != projection {
				return fault.New(403, "forbidden", "wrong fixed baseline")
			}
			return nil
		}
		return store.Reader(owner, scope.Application, func(ctx context.Context, _ custody.ReadScope) error { return scope.Authorize(ctx) }, gate, custody.ReadPolicy{Historical: gate})
	}}
	return f
}

func (f *sourceOriginalFixture) server(t *testing.T, service sourceoriginals.Service) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	(SourceOriginals{Identity: f.identity, Service: service}).Install(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}
func (f *sourceOriginalFixture) sdk(t *testing.T, server *httptest.Server, app identity.Registration) *client.Client {
	t.Helper()
	sdk, err := client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sdk.CloseIdleConnections)
	return sdk
}

func TestSourceOriginalHTTPRealCustodySDKOrdinaryBrowserAndIndependentPlugin(t *testing.T) {
	f := newSourceOriginalFixture(t)
	server := f.server(t, f.service)
	sdk := f.sdk(t, server, f.app)
	ctx := context.Background()
	for _, token := range []string{f.browser.Token, f.plugin.Token} {
		metadata, err := sdk.SourceOriginal(ctx, token, f.request.AssetID, 4<<20)
		if err != nil || metadata.MIME != "image/png" || metadata.SHA256 != f.request.SHA256 || metadata.Schema != 1 {
			t.Fatal(metadata, err)
		}
		var dst bytes.Buffer
		if err = sdk.CopySourceOriginal(ctx, token, metadata, 4<<20, &dst); err != nil || !bytes.Equal(dst.Bytes(), f.body) {
			t.Fatal("complete original copy", err)
		}
	}
	if err := f.identity.Store.Revoke(ctx, f.browser.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := sdk.SourceOriginal(ctx, f.browser.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("revoked browser read")
	}
	if _, err := sdk.SourceOriginal(ctx, f.plugin.Token, f.request.AssetID, 4<<20); err != nil {
		t.Fatal("independent plugin was silently treated as old browser", err)
	}
}

func TestSourceOriginalHTTPRejectsForeignAccountApplicationGateAndMissingWiring(t *testing.T) {
	f := newSourceOriginalFixture(t)
	server := f.server(t, f.service)
	sdk := f.sdk(t, server, f.app)
	ctx := context.Background()
	other, err := f.identity.Store.Create(ctx, "other-source-user", "Other synthetic", "test-password-456", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.identity.Store.Grant(ctx, other.ID, f.app.ID); err != nil {
		t.Fatal(err)
	}
	foreign, err := f.identity.Store.Issue(ctx, other.ID, f.app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.SourceOriginal(ctx, foreign.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("cross account read")
	}
	otherApp, err := f.identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:19389", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.identity.Store.Grant(ctx, f.account.ID, otherApp.ID); err != nil {
		t.Fatal(err)
	}
	otherToken, err := f.identity.Store.Issue(ctx, f.account.ID, otherApp.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.sdk(t, server, otherApp).SourceOriginal(ctx, otherToken.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("cross application read")
	}
	if _, err = sdk.SourceOriginal(ctx, otherToken.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("audience substitution")
	}
	f.gate.Store(false)
	if _, err = sdk.SourceOriginal(ctx, f.browser.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("inactive import gate read")
	}
	f.gate.Store(true)
	missing := f.server(t, sourceoriginals.Service{})
	if _, err = f.sdk(t, missing, f.app).SourceOriginal(ctx, f.browser.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("unconfigured original source")
	}
	if _, err = sdk.SourceOriginal(ctx, f.browser.Token, f.request.AssetID, 16); err == nil {
		t.Fatal("caller byte limit ignored")
	}
	for _, suffix := range []string{"?owner=source-legacy-owner", "?path=/etc/passwd", "/content?mode=current"} {
		req, _ := http.NewRequest("GET", server.URL+"/v1/applications/"+f.app.ID+"/source-originals/"+f.request.AssetID+suffix, nil)
		req.Header.Set("Authorization", "Bearer "+f.app.Token)
		req.Header.Set("X-FPL-User-Session", f.browser.Token)
		response, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != 422 {
			t.Fatal("query override accepted", response.StatusCode)
		}
	}
	if err = f.identity.Store.RevokeApplication(ctx, f.account.ID, f.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.SourceOriginal(ctx, f.plugin.Token, f.request.AssetID, 4<<20); err == nil {
		t.Fatal("revoked application grant read")
	}
}

type sourceOriginalWriter struct {
	bytes.Buffer
	after func()
	once  bool
}

func (w *sourceOriginalWriter) Write(p []byte) (int, error) {
	n, e := w.Buffer.Write(p)
	if !w.once {
		w.once = true
		w.after()
	}
	return n, e
}

func TestSourceOriginalCopyLateRevocationNeverReturnsConfirmedBytes(t *testing.T) {
	for _, kind := range []string{"user-session", "component-gate", "service-credential"} {
		t.Run(kind, func(t *testing.T) {
			f := newSourceOriginalFixture(t)
			server := f.server(t, f.service)
			sdk := f.sdk(t, server, f.app)
			ctx := context.Background()
			metadata, err := sdk.SourceOriginal(ctx, f.browser.Token, f.request.AssetID, 4<<20)
			if err != nil {
				t.Fatal(err)
			}
			w := &sourceOriginalWriter{after: func() {
				var e error
				switch kind {
				case "user-session":
					e = f.identity.Store.Revoke(ctx, f.browser.Token)
				case "component-gate":
					f.gate.Store(false)
				case "service-credential":
					e = f.identity.Store.RemoveApplication(ctx, f.app.ID)
				}
				if e != nil {
					t.Error(e)
				}
			}}
			if err = sdk.CopySourceOriginal(ctx, f.browser.Token, metadata, 4<<20, w); err == nil {
				t.Fatal("late revoked copy falsely confirmed")
			}
			if w.Len() == 0 {
				t.Fatal("test did not observe a partially delivered original")
			}
		})
	}
}

func TestSourceOriginalHTTPRejectsCredentialSubstitutionRangeAndUnvalidatedArchive(t *testing.T) {
	f := newSourceOriginalFixture(t)
	server := f.server(t, f.service)
	ctx := context.Background()
	core, err := f.identity.Store.Issue(ctx, f.account.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"core-session", "service-as-user", "duplicate-user", "origin", "cookie", "range"} {
		t.Run(kind, func(t *testing.T) {
			r, _ := http.NewRequest("GET", server.URL+"/v1/applications/"+f.app.ID+"/source-originals/"+f.request.AssetID+"/content", nil)
			r.Header.Set("Authorization", "Bearer "+f.app.Token)
			r.Header.Set("X-FPL-User-Session", f.browser.Token)
			switch kind {
			case "core-session":
				r.Header.Set("X-FPL-User-Session", core.Token)
			case "service-as-user":
				r.Header.Set("X-FPL-User-Session", f.app.Token)
			case "duplicate-user":
				r.Header.Add("X-FPL-User-Session", f.browser.Token)
			case "origin":
				r.Header.Set("Origin", "http://127.0.0.1:19388")
			case "cookie":
				r.Header.Set("Cookie", "core_session="+core.Token)
			case "range":
				r.Header.Set("Range", "bytes=0-15")
			}
			response, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode < 400 || response.StatusCode >= 500 {
				t.Fatal("credential/range override", kind, response.StatusCode)
			}
		})
	}
	// A committed quarantine alias is insufficient. An invalid media format
	// cannot obtain a provider projection or reach this fixed-baseline reader.
	bad := f.request
	bad.AssetID, bad.RequestID = uuid.NewString(), uuid.NewString()
	bad.Filename, bad.MIME = "not-an-image.png", "image/png"
	body := []byte("not a PNG, only archived synthetic bytes")
	bad.SHA256, bad.ByteSize = sourceOriginalHash(body), int64(len(body))
	file, err := os.CreateTemp(t.TempDir(), "unverified-")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err = file.Write(body); err != nil {
		t.Fatal(err)
	}
	if _, err = f.custody.ImportQuarantined(ctx, bad, file); err != nil {
		t.Fatal(err)
	}
	if _, err = f.custody.ValidateOriginal(ctx, bad.Owner, bad.AssetID, bad.MaxBytes, func(context.Context, custody.Alias) error { return nil }); err == nil {
		t.Fatal("bad PNG gained original format proof")
	}
	if _, err = f.sdk(t, server, f.app).SourceOriginal(ctx, f.browser.Token, bad.AssetID, 4<<20); err == nil {
		t.Fatal("unvalidated archive became readable")
	}
}
