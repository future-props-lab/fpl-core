package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestSourcePublicationRequiresFreshMatchingCoreProofBeforeReleaseAndRestart(t *testing.T) {
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(base, 0700)
	root := filepath.Join(base, "visual")
	var proof protocol.SourcePublication
	wrong := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/applications/dsh-visual-workshop/source-publication" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("s", 43) {
			t.Error("incorrect service request")
			w.WriteHeader(403)
			return
		}
		var q map[string]string
		if json.NewDecoder(r.Body).Decode(&q) != nil || q["bridge_token"] != "synthetic-bridge" || q["provider_sha256"] != proof.ProviderSHA256 {
			t.Error("incorrect scope request")
		}
		p := proof
		if wrong {
			p.AccountID = "another"
		}
		json.NewEncoder(w).Encode(p)
	}))
	defer server.Close()
	calls := 0
	d := installationDefinition(t, &calls)
	d.ApplicationID = "dsh-visual-workshop"
	config := IdentityConfig{ID: d.ApplicationID, Origin: server.URL, Token: strings.Repeat("s", 43)}
	binding := installationRecord{Schema: 1, CoreOrigin: server.URL, InstallationBinding: protocol.InstallationBinding{ApplicationID: d.ApplicationID, ApplicationOrigin: "http://127.0.0.1:9361", AccountID: "original", BridgeID: "bridge"}}
	if err := d.initializeConfig(ctx, root, config, &binding); err != nil {
		t.Fatal(err)
	}
	owner, err := d.owned(root)
	if err != nil {
		t.Fatal(err)
	}
	privatefile.JSON(filepath.Join(root, "desktop-entry.json"), desktopEntryRecord{1, owner.Instance, d.ApplicationID, "original", server.URL, binding.ApplicationOrigin, "synthetic-bridge"})
	privatefile.JSON(filepath.Join(root, ".storage-paused"), map[string]string{"reason": "source-import"})
	ack := []byte(`{"synthetic":"stopped-provider-ack"}`)
	privatefile.Write(filepath.Join(root, "visual-source-publication.json"), ack)
	h := sha256.Sum256(ack)
	digest := hex.EncodeToString(h[:])
	proof = protocol.SourcePublication{Version: 1, Scope: "visual", State: "published", CoreInstance: "core-one", ApplicationID: d.ApplicationID, ApplicationInstance: owner.Instance, AccountID: "original", CoreOrigin: server.URL, ApplicationOrigin: binding.ApplicationOrigin, ProviderSHA256: digest, IdentitySHA256: strings.Repeat("a", 64), ManifestSHA256: strings.Repeat("b", 64)}
	verify := func(ctx context.Context, p PausedInstallation) error { return p.Check(ctx) }
	if err := ActivateSourceVisual(ctx, root, digest, verify); err == nil {
		t.Fatal("wrong Core owner cleared pause")
	}
	if _, err := os.Stat(filepath.Join(root, ".storage-paused")); err != nil {
		t.Fatal("pause lost after rejected proof")
	}
	wrong = false
	if err := ActivateSourceVisual(ctx, root, digest, verify); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".storage-paused")); !os.IsNotExist(err) {
		t.Fatal("pause not released")
	}
	if _, err := privatefile.Read(filepath.Join(root, ".source-import-pause"), 4096); err != nil {
		t.Fatal("original pause evidence lost")
	}
	core, err := client.New(config.Origin, config.ID, config.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer core.CloseIdleConnections()
	if err := checkSourcePublication(ctx, root, core); err != nil {
		t.Fatal("matching restart proof rejected", err)
	}
	witness, err := OpenPublishedInstallation(ctx, root, d.ApplicationID)
	if err != nil {
		t.Fatal("published installation handover witness", err)
	}
	if witness.Publication() != proof {
		t.Fatal("witness changed original account/source binding")
	}
	if _, err = json.Marshal(witness); err == nil {
		t.Fatal("private installation witness serialized")
	}
	proof.CoreInstance = "replacement-core"
	if err = witness.Check(ctx); err == nil {
		t.Fatal("handover accepted replacement Core proof")
	}
	witness.Close()
	if err = witness.Check(ctx); err == nil {
		t.Fatal("closed handover witness remained valid")
	}
	if err := checkSourcePublication(ctx, root, core); err == nil {
		t.Fatal("restart adopted changed Core instance")
	}
}
