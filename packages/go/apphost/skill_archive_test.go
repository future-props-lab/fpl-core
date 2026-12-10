package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type skillArchiveTestAuthority struct {
	testAuthority
	corrupt, revoke bool
}

func (a *skillArchiveTestAuthority) ReadSkill(_ context.Context, token string, q protocol.SkillRead) (json.RawMessage, error) {
	if token != "synthetic-token" || q.ID != "skill" || q.Version != "v1" || q.View != "version" {
		panic("wrong scope")
	}
	if a.revoke {
		a.revoked = true
	}
	return json.RawMessage(`{"version":"v1"}`), nil
}
func (*skillArchiveTestAuthority) SkillMedia(context.Context, string, string, string, string) (*http.Response, error) {
	panic("wrong byte port")
}
func (a *skillArchiveTestAuthority) SkillArchive(_ context.Context, token, id, version string) (*http.Response, error) {
	if token != "synthetic-token" || id != "skill" || version != "v1" {
		panic("wrong audience")
	}
	const body = "synthetic archive receipt"
	sum := sha256.Sum256([]byte(body))
	digest := hex.EncodeToString(sum[:])
	if a.corrupt {
		digest = strings.Repeat("0", 64)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/zip"}, "X-Fpl-File-Sha256": []string{digest}}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}, nil
}
func TestSkillArchiveGatewayVerifiesBytesBeforeSendingAndRefreshesAuthorization(t *testing.T) {
	for _, mode := range []string{"valid", "corrupt", "revoked", "anonymous"} {
		t.Run(mode, func(t *testing.T) {
			a := &skillArchiveTestAuthority{corrupt: mode == "corrupt", revoke: mode == "revoked"}
			h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
			if err != nil {
				t.Fatal(err)
			}
			for _, prefix := range []string{"/v1/integrations/skills/", "/v1/core/integrations/skills/"} {
				a.revoked = false
				r := httptest.NewRequest("GET", "http://127.0.0.1:9364"+prefix+"skill/versions/v1/content", nil)
				if mode != "anonymous" {
					r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
				}
				w := httptest.NewRecorder()
				h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
				if mode == "valid" {
					if w.Code != 200 || w.Body.String() != "synthetic archive receipt" || w.Header().Get("Content-Type") != "application/zip" {
						t.Fatal(w.Code, w.Body.String())
					}
				} else if w.Code == 200 || strings.Contains(w.Body.String(), "synthetic archive receipt") {
					t.Fatal("unverified bytes escaped", mode, w.Code)
				}
			}
		})
	}
}
