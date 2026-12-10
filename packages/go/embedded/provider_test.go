package embedded

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func config(t *testing.T, application string) apphost.EmbeddedConfig {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	return apphost.EmbeddedConfig{Root: filepath.Join(parent, "core"), ApplicationID: application, Origin: "http://127.0.0.1:19871"}
}

func TestEmbeddedUnknownModelTaskSurvivesRestartWithoutResubmission(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial result\"}}]}\n\n")
	}))
	defer upstream.Close()
	ctx := context.Background()
	cfg := config(t, "dsh-visual-workshop")
	p := Provider{}
	grant, err := p.Initialize(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := p.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { runtime.Close() }()
	login, err := runtime.Core.LocalDesktopSession(ctx, grant.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"expected_catalog_revision": 0, "name": "Synthetic stream", "kind": "openai", "base_url": upstream.URL, "api_key": "synthetic-only"})
	_, err = runtime.Core.MutateModelCatalog(ctx, login.Token, protocol.CatalogMutation{Entity: "provider", Action: "create", ID: "p-recovery", Input: body})
	if err != nil {
		t.Fatal(err)
	}
	_, err = runtime.Core.MutateModelCatalog(ctx, login.Token, protocol.CatalogMutation{Entity: "model", Action: "create", ID: "model-recovery", Parent: "p-recovery", Input: json.RawMessage(`{"expected_catalog_revision":1,"slug":"example","label":"Synthetic","enabled":true,"capabilities":["chat"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.Execution{RequestID: "unknown-stream", SessionID: "embedded-isolated", ConnectionID: "p-recovery", Model: "example", Prompt: "Synthetic request"}
	task, err := runtime.Core.Submit(ctx, login.Token, request)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err = runtime.Core.Task(ctx, login.Token, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status == "interrupted" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if task.Status != "interrupted" || calls.Load() != 1 {
		t.Fatal("unknown result not preserved", task.Status, calls.Load())
	}
	if err = runtime.Close(); err != nil {
		t.Fatal(err)
	}
	runtime, err = p.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	read, err := runtime.Core.Task(ctx, login.Token, task.ID)
	if err != nil || read.Status != "interrupted" || read.ID != task.ID {
		t.Fatal("restart changed unknown task", err)
	}
	replay, err := runtime.Core.Submit(ctx, login.Token, request)
	if err != nil || replay.ID != task.ID {
		t.Fatal("lost original request receipt", err)
	}
	if calls.Load() != 1 {
		t.Fatal("restart/replay issued the model again", calls.Load())
	}
}
func TestEmbeddedLocalIdentityAndIndependentStoresWithoutCoreListener(t *testing.T) {
	ctx := context.Background()
	p := Provider{}
	one, two := config(t, "dsh-visual-workshop"), config(t, "dsh-video-editor")
	g1, err := p.Initialize(ctx, one)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := p.Initialize(ctx, two)
	if err != nil {
		t.Fatal(err)
	}
	if g1.AccountID == g2.AccountID {
		t.Fatal("separate new workspaces share identity")
	}
	r1, err := p.Open(ctx, one)
	if err != nil {
		t.Fatal(err)
	}
	defer r1.Close()
	r2, err := p.Open(ctx, two)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	login, err := r1.Core.LocalDesktopSession(ctx, g1.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	if login.Account.ID != g1.AccountID {
		t.Fatal("different local owner")
	}
	me, err := r1.Core.Introspect(ctx, login.Token)
	if err != nil || me.Account.ID != g1.AccountID {
		t.Fatal(err)
	}
	if _, err = r2.Core.Introspect(ctx, login.Token); err == nil {
		t.Fatal("another app accepted session")
	}
	if _, err = r1.Core.LocalDesktopSession(ctx, g2.Bridge.Token); err == nil {
		t.Fatal("foreign installation accepted")
	}
	_, err = r1.Core.MutateModelCatalog(ctx, login.Token, protocol.CatalogMutation{Entity: "provider", Action: "create", Input: json.RawMessage(`{"expected_catalog_revision":0,"name":"Only Visual","kind":"openai","api_key":"synthetic-key"}`)})
	if err != nil {
		t.Fatal(err)
	}
	local2, err := r2.Core.LocalDesktopSession(ctx, g2.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	other, err := r2.Core.ModelCatalog(ctx, local2.Token)
	if err != nil || strings.Contains(string(other), "Only Visual") {
		t.Fatal("model config leaked", err)
	}
	exported, err := r1.Core.ExportModelConfig(ctx, login.Token)
	if err != nil {
		t.Fatal(err)
	}
	expected := int64(0)
	imported, err := r2.Core.ImportModelConfig(ctx, local2.Token, modelconfig.ImportRequest{Expected: &expected, Mode: "merge", Document: exported})
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Mapping.Providers) != 1 || strings.Contains(string(imported.Catalog), "synthetic-key") {
		t.Fatal("configuration exchange failed or leaked credentials")
	}
	if err = r1.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = r2.Core.Health(ctx); err != nil {
		t.Fatal("closing Visual stopped another app", err)
	}
	r1, err = p.Open(ctx, one)
	if err != nil {
		t.Fatal(err)
	}
	defer r1.Close()
	read, err := r1.Core.ModelCatalog(ctx, login.Token)
	if err != nil || !strings.Contains(string(read), "Only Visual") || strings.Contains(string(read), "synthetic-key") {
		t.Fatal("restart lost config/session or leaked key", err)
	}
	if _, err = p.Initialize(ctx, one); err == nil {
		t.Fatal("overwrote existing workspace")
	}
	if _, err = p.Open(ctx, apphost.EmbeddedConfig{Root: one.Root, ApplicationID: two.ApplicationID, Origin: one.Origin}); err == nil {
		t.Fatal("adopted another app")
	}
}

func TestAllWorkshopIdentitiesUseTheirOwnEmbeddedCore(t *testing.T) {
	for _, application := range []string{"dsh-visual-workshop", "dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop", "dsh-galgame-workshop", "dsh-audio-annotation"} {
		t.Run(application, func(t *testing.T) {
			ctx := context.Background()
			cfg := config(t, application)
			provider := Provider{}
			grant, err := provider.Initialize(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := provider.Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer runtime.Close()
			login, err := runtime.Core.LocalDesktopSession(ctx, grant.Bridge.Token)
			if err != nil {
				t.Fatal(err)
			}
			if login.Account.ID != grant.AccountID || runtime.Core.ApplicationID() != application {
				t.Fatal("cross-application identity")
			}
		})
	}
}
