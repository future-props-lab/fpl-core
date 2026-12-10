package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestAssistantFileStreamingSDKUsesOriginalBrowserAndChecksProvenance(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	srv.Config.Handler = Boundary(b.Identity.Origin, mux)
	srv.Start()
	defer srv.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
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
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	raw, err := sdk.Assistant(ctx, session.Token, "assistant.create", protocol.AssistantRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var conversation protocol.Conversation
	json.Unmarshal(raw, &conversation)
	payload := bytes.Repeat([]byte{0, 1, 2, 255}, (1<<18)+1)
	file, err := sdk.ImportAssistantFile(ctx, session.Token, conversation.ID, "binary.bin", bytes.NewReader(payload))
	if err != nil || file.Bytes != int64(len(payload)) {
		t.Fatal(file, err)
	}
	response, err := sdk.AssistantFileContent(ctx, session.Token, conversation.ID, "imports", "binary.bin")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || !bytes.Equal(data, payload) || response.Header.Get("X-FPL-File-SHA256") != file.SHA256 {
		t.Fatal("binary streaming receipt changed", err)
	}
	if _, err = sdk.ImportAssistantFile(ctx, session.Token, conversation.ID, "binary.bin", bytes.NewReader([]byte("overwrite"))); err == nil {
		t.Fatal("import overwrote original")
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.AssistantFileContent(ctx, plugin.Token, conversation.ID, "imports", "binary.bin"); err == nil {
		t.Fatal("plugin inherited browser file transfer")
	}
	if _, err = sdk.ImportAssistantFile(ctx, plugin.Token, conversation.ID, "forbidden.bin", bytes.NewReader(payload)); err == nil {
		t.Fatal("plugin created browser upload")
	}
	if _, err = sdk.ImportAssistantFile(ctx, session.Token, conversation.ID, "../escape", bytes.NewReader(payload)); err == nil {
		t.Fatal("SDK filename traversal accepted")
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.AssistantFileContent(ctx, session.Token, conversation.ID, "imports", "binary.bin")
	var failure *client.Error
	if !errors.As(err, &failure) || (failure.Status != 401 && failure.Status != 403) {
		t.Fatal("revoked browser file accessible", err)
	}
}
