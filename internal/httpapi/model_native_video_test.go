package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/client"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/protocol"
)

// A Source-compatible fake supplier returns a real PNG as an inline result.
// The old generic inline branch accepts its declared MIME even for type=video;
// this tests byte custody/public SDK, not actual paid video inference or codecs.
func TestNativeModelSDKPublishesInlineBytesThroughRealAccountStores(t *testing.T) {
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(original.Bytes())
	var submits, polls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "synthetic-provider-secret" {
			t.Error("supplier credential contract changed")
		}
		if r.Method == "POST" {
			submits.Add(1)
			fmt.Fprint(w, `{"code":"success","data":{"task_id":"private-original-job"}}`)
			return
		}
		polls.Add(1)
		// URL precedes type, status follows results: no candidate may publish
		// before protocol selection and the final completed state are known.
		fmt.Fprintf(w, `{"code":"success","data":{"results":[{"url":%q,"type":"video"}],"status":"completed"}}`, uri)
	}))
	defer provider.Close()
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	server := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + server.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	server.Config.Handler = Boundary(b.Identity.Origin, mux)
	server.Start()
	defer server.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:33337", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	secret := "synthetic-provider-secret"
	_, err = tenant.Catalog.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "native-video", Name: "Synthetic video", Kind: "autodl_video", BaseURL: provider.URL, Enabled: true, Models: []catalog.Model{{ID: "native-video-model", Slug: "minimax_h3_lightx2v_no_pic", Enabled: true, Capabilities: []string{"video_generation"}}}}}, Defaults: map[string]string{"video_generation": "native-video-model"}}, 0, "PROVIDER_native_video", &secret)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	input := protocol.Execution{RequestID: "native-inline-once", Capability: "video_generation", Prompt: "synthetic source-contract fixture"}
	task, err := sdk.Submit(ctx, session.Token, input)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		task, err = sdk.Task(ctx, session.Token, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Outcome != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if task.Outcome == nil || task.Outcome.Status != "completed" || task.Status != "completed" {
		t.Fatal("native inline model did not publish confirmed result", task.Status)
	}
	var result struct {
		Resources []protocol.Resource `json:"resources"`
	}
	if err = json.Unmarshal(task.Result, &result); err != nil || len(result.Resources) != 1 {
		t.Fatal("missing actual resource receipt", err)
	}
	resource := result.Resources[0]
	actual, err := sdk.ResourceBytes(ctx, session.Token, resource, 1<<20)
	if err != nil || !bytes.Equal(actual, original.Bytes()) || resource.MIMEType != "image/png" || resource.ApplicationID != app.ID {
		t.Fatal("native SDK returned different original bytes or owner", err)
	}
	public, _ := json.Marshal(task)
	if strings.Contains(string(public), uri) || strings.Contains(string(public), "private-original-job") || strings.Contains(string(public), secret) || strings.Contains(string(public), session.Token) {
		t.Fatal("private supplier/session material escaped task")
	}
	if repeated, err := sdk.Submit(ctx, session.Token, input); err != nil || repeated.ID != task.ID {
		t.Fatal("same request lost original receipt", err)
	}
	if repeated, err := sdk.ReconcileTask(ctx, session.Token, task.ID); err != nil || repeated.Outcome == nil {
		t.Fatal("known reconciliation lost result", err)
	}
	if submits.Load() != 1 || polls.Load() != 1 {
		t.Fatal("SDK replay repeated supplier request", submits.Load(), polls.Load())
	}
	private, err := tenant.Store.Task(ctx, task.ID)
	if err != nil || private.CredentialID == "" {
		t.Fatal("model session was not persisted privately", err)
	}
	if err = b.Identity.Store.Revoke(ctx, session.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.ReconcileTask(ctx, session.Token, task.ID); err == nil {
		t.Fatal("revoked app session could read confirmed task")
	}
}
