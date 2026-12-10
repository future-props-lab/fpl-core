package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

type localDesktopRecord struct {
	Schema                                              int `json:"schema_version"`
	Instance, IdentitySHA, AccountID, CoreOrigin, State string
	Applications                                        map[string]identity.LocalDesktopApplication
}

func loadLocalDesktop(ctx context.Context, stored ownedStorage, accounts *identity.Store, origin string, scopes ...*tenants.SourceVisualScope) (*httpapi.LocalDesktop, error) {
	path := filepath.Join(stored.Path, "local-desktop.json")
	raw, err := privatefile.Read(path, 64<<10)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record localDesktopRecord
	if json.Unmarshal(raw, &record) != nil || record.Schema != 1 || record.Instance != stored.Record.Instance || record.State != "ready" || record.CoreOrigin != origin || len(record.Applications) == 0 {
		return nil, fmt.Errorf("原本机身份运行绑定不可核验")
	}
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil || len(imports) != 1 || imports[0] != record.IdentitySHA {
		return nil, fmt.Errorf("原本机身份来源回执不一致")
	}
	for id, value := range record.Applications {
		if value.AccountID != record.AccountID || value.CoreOrigin != origin || value.Application.ID != id {
			return nil, fmt.Errorf("本机应用原身份范围变化")
		}
	}
	want := sha256.Sum256(raw)
	return &httpapi.LocalDesktop{Applications: record.Applications, AdmitApplication: func(ctx context.Context, application string) error {
		if len(scopes) == 1 && scopes[0] != nil {
			return scopes[0].AdmitApplication(ctx, record.AccountID, application)
		}
		return tenants.CheckSourceImportGate(stored.Path)
	}, CheckRuntime: func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := ownedRoot(stored.Path)
		if err != nil || current.Record != stored.Record {
			return fmt.Errorf("本机实例变化")
		}
		if len(scopes) == 1 && scopes[0] != nil {
			if err := scopes[0].AdmitApplication(ctx, record.AccountID, "dsh-visual-workshop"); err != nil {
				return err
			}
		} else if err := tenants.CheckSourceImportGate(stored.Path); err != nil {
			return err
		}
		now, err := privatefile.Read(path, 64<<10)
		if err != nil || sha256.Sum256(now) != want {
			return fmt.Errorf("本机原身份配置变化")
		}
		return nil
	}}, nil
}

type localDesktopRequest struct {
	CoreRoot          string `json:"core_root"`
	IdentitySHA       string `json:"identity_sha256"`
	AccountID         string `json:"account_id"`
	CoreOrigin        string `json:"core_origin"`
	ApplicationID     string `json:"application_id"`
	ApplicationOrigin string `json:"application_origin"`
	OutputDirectory   string `json:"output_directory"`
}

func readLocalDesktopRequest(path string) (localDesktopRequest, error) {
	var q localDesktopRequest
	invalid := fmt.Errorf("本机迁入配置请求无效")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return q, invalid
	}
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return q, invalid
	}
	raw, err := privatefile.Read(path, 16<<10)
	if err != nil {
		return q, invalid
	}
	// This request is a flat string object. Reject duplicate, null and unknown
	// keys before decoding, including case aliases that encoding/json accepts.
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return q, invalid
	}
	seen := map[string]bool{}
	allowed := map[string]bool{"core_root": true, "identity_sha256": true, "account_id": true, "core_origin": true, "application_id": true, "application_origin": true, "output_directory": true}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] || !allowed[key] {
			return q, invalid
		}
		seen[key] = true
		var value string
		if d.Decode(&value) != nil || value == "" || strings.TrimSpace(value) != value {
			return q, invalid
		}
	}
	if _, err = d.Token(); err != nil || len(seen) != len(allowed) {
		return q, invalid
	}
	if _, err = d.Token(); err != io.EOF || json.Unmarshal(raw, &q) != nil {
		return q, invalid
	}
	if !localSourceApplication(q.ApplicationID) || len(q.AccountID) > 128 {
		return q, invalid
	}
	if _, err = httpguard.Origin(q.CoreOrigin); err != nil {
		return q, invalid
	}
	if _, err = httpguard.Origin(q.ApplicationOrigin); err != nil {
		return q, invalid
	}
	for _, root := range []string{q.CoreRoot, q.OutputDirectory} {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return q, invalid
		}
	}
	return q, nil
}

func desktopSecret() (string, error) {
	var b [32]byte
	_, e := rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:]), e
}

// configureLocalDesktop is stopped, explicit machine configuration for the
// approved original identity. It publishes neither activation nor a session.
// The private intent precedes SQL, so an interrupted retry retains its exact
// service/installation credentials rather than generating replacements.
func configureLocalDesktop(ctx context.Context, requestFile string) error {
	q, err := readLocalDesktopRequest(requestFile)
	if err != nil {
		return err
	}
	stored, err := ownedRoot(q.CoreRoot)
	if err != nil {
		return err
	}
	lock, err := lifecycle.Acquire(stored.Path)
	if err != nil {
		return err
	}
	defer lock.Close()
	sha, err := tenants.SourceAuthorizationDigest(stored.Path)
	if err != nil || sha != q.IdentitySHA {
		return fmt.Errorf("本机原身份迁入屏障不匹配")
	}
	accounts, err := identity.Open(ctx, filepath.Join(stored.Path, "identity"))
	if err != nil {
		return err
	}
	defer accounts.Close()
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil || len(imports) != 1 || imports[0] != sha {
		return fmt.Errorf("本机原身份回执不匹配")
	}
	if _, err = privatefile.CheckRoot(q.OutputDirectory); err != nil {
		return err
	}
	path := filepath.Join(stored.Path, "local-desktop.json")
	record := localDesktopRecord{Schema: 1, Instance: stored.Record.Instance, IdentitySHA: sha, AccountID: q.AccountID, CoreOrigin: q.CoreOrigin, State: "preparing", Applications: map[string]identity.LocalDesktopApplication{}}
	if existing, e := privatefile.Read(path, 64<<10); e == nil {
		if json.Unmarshal(existing, &record) != nil || record.Schema != 1 || record.Instance != stored.Record.Instance || record.IdentitySHA != sha || record.AccountID != q.AccountID || record.CoreOrigin != q.CoreOrigin || record.Applications == nil || (record.State != "preparing" && record.State != "ready") {
			return fmt.Errorf("已有本机原身份绑定不一致")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	value, exists := record.Applications[q.ApplicationID]
	if !exists {
		clientToken, e := desktopSecret()
		if e != nil {
			return e
		}
		bridgeToken, e := desktopSecret()
		if e != nil {
			return e
		}
		value = identity.LocalDesktopApplication{AccountID: q.AccountID, CoreOrigin: q.CoreOrigin, Application: identity.Application{ID: q.ApplicationID, Origin: q.ApplicationOrigin, Callback: "/apps/auth/callback"}, ClientToken: clientToken, Bridge: protocol.InstallationBridge{ID: uuid.NewString(), Name: "本机桌面入口", Token: bridgeToken}}
		record.Applications[q.ApplicationID] = value
		record.State = "preparing"
		if err = privatefile.JSON(path, record); err != nil {
			return err
		}
	} else if value.AccountID != q.AccountID || value.CoreOrigin != q.CoreOrigin || value.Application.Origin != q.ApplicationOrigin {
		return fmt.Errorf("已有本机应用地址或原账号绑定变化")
	}
	grant, err := accounts.ConfigureLocal(ctx, value)
	if err != nil {
		return err
	}
	record.State = "ready"
	if err = privatefile.JSON(path, record); err != nil {
		return err
	}
	output := filepath.Join(q.OutputDirectory, "installation.json")
	if old, e := privatefile.Read(output, 16<<10); e == nil {
		var prior protocol.InstallationGrant
		if json.Unmarshal(old, &prior) != nil {
			return fmt.Errorf("已有本机安装回执不可核验")
		}
		a, _ := json.Marshal(prior)
		b, _ := json.Marshal(grant)
		if string(a) != string(b) {
			return fmt.Errorf("已有本机安装回执冲突")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if err = privatefile.JSON(output, grant); err != nil {
		return err
	}
	fmt.Println(`{"state":"local_desktop_configured","activated":false,"session_issued":false}`)
	return nil
}

func localSourceApplication(application string) bool {
	switch application {
	case "dsh-visual-workshop", "dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop":
		return true
	}
	return false
}
