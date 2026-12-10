package assetapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func TestContentIdentityHTTPActualOriginalsStrictInputAndFreshAuthorization(t *testing.T) {
	h := thumbnailFixture(t, nil)
	image := thumbnailVectors(t)[0].Original
	a := uploadThumbnail(t, h, "identity-a", image, "image/png", "one.png", "owner")
	b := uploadThumbnail(t, h, "identity-b", image, "image/png", "other.png", "owner")
	// Library and content coexist on the same host and explicit scope.
	mux := http.NewServeMux()
	(Library{Store: h.files, IdentityScope: assets.VisualProject}).Install(mux)
	host, e := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9362", CoreOrigin: "http://127.0.0.1:19310", Core: h.authority, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	handler := host.Handler(mux)
	body := []byte(`{"asset_ids":["` + a.ID + `","` + b.ID + `","` + a.ID + `"]}`)
	w := projectLibraryCall(handler, "POST", "/v1/files/content-identities", "application/json", body, true)
	var out assets.ContentIdentities
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || len(out.Items) != 2 || len(out.Items[0].EquivalentIDs) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "storage_key") || strings.Contains(w.Body.String(), "owner_user_id") {
		t.Fatal("custody leaked")
	}
	for _, bad := range []string{`{"asset_ids":[]}`, `{"asset_ids":[1]}`, `{"asset_ids":["` + a.ID + `"],"unknown":true}`, `{"asset_ids":null}`} {
		w = projectLibraryCall(handler, "POST", "/v1/files/content-identities", "application/json", []byte(bad), true)
		if w.Code != 422 {
			t.Fatal("Source request accepted", bad, w.Code, w.Body.String())
		}
	}
	w = projectLibraryCall(handler, "POST", "/v1/files/content-identities", "application/json", body, false)
	if w.Code != 403 {
		t.Fatal("CSRF", w.Code)
	}
	h.authority.revoked = true
	w = projectLibraryCall(handler, "POST", "/v1/files/content-identities", "application/json", body, true)
	if w.Code != 401 || strings.Contains(w.Body.String(), a.ID) {
		t.Fatal("revoked identity returned", w.Code)
	}
}

type identityRevokingAuthority struct {
	thumbnailAuthority
	at int
}

func (a *identityRevokingAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	if a.checks+1 == a.at {
		a.revoked = true
	}
	return a.thumbnailAuthority.Introspect(ctx, token)
}
func TestContentIdentityHTTPLateRevocationCannotExposeMeasuredIdentity(t *testing.T) {
	h := thumbnailFixture(t, nil)
	data := thumbnailVectors(t)[0].Original
	file := uploadThumbnail(t, h, "late-identity", data, "image/png", "measured.png", "owner")
	authority := &identityRevokingAuthority{at: 4}
	host, e := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9362", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	(Library{Store: h.files, IdentityScope: assets.VisualProject}).Install(mux)
	body := []byte(`{"asset_ids":["` + file.ID + `"]}`)
	w := projectLibraryCall(host.Handler(mux), "POST", "/v1/files/content-identities", "application/json", body, true)
	if w.Code != 401 || authority.checks < 4 || strings.Contains(w.Body.String(), file.ID) || strings.Contains(w.Body.String(), "content_key") {
		t.Fatal("late measured data returned", w.Code, w.Body.String(), authority.checks)
	}
}
