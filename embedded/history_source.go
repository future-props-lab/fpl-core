package embedded

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"path/filepath"
)

// A supplemental history read must not borrow the source's exclusive import or
// worker lock. Immutable publication pins and a read-only account snapshot bind
// the running source without opening writable stores or releasing its barrier.
type historySource struct {
	root     string
	handover sourceHandover
	pins     map[string]string
	account  *identity.WorkspaceAccountSnapshot
}

func captureHistorySource(ctx context.Context, root string, h sourceHandover) (*historySource, error) {
	s := &historySource{root: root, handover: h, pins: map[string]string{}}
	for _, relative := range []string{"owner.json", "provisioning/source-import.json", "provisioning/" + handoverHash([]byte(h.Account)) + ".json", "accounts/" + handoverHash([]byte(h.Account)) + "/profile.json", "accounts/" + handoverHash([]byte(h.Account)) + "/access/secret.key", "source-history/origin.json", "source-history/receipt.json"} {
		raw, e := privatefile.Read(filepath.Join(root, relative), 128<<10)
		if e != nil {
			return nil, e
		}
		s.pins[relative] = handoverHash(raw)
	}
	raw, e := privatefile.Read(filepath.Join(root, "owner.json"), 4096)
	if e != nil {
		return nil, e
	}
	var owner struct {
		Schema                     int `json:"schema_version"`
		Service, Runtime, Instance string
	}
	if json.Unmarshal(raw, &owner) != nil || owner.Schema != 1 || owner.Service != "fpl-core" || owner.Runtime != "go" || owner.Instance != h.Original.CoreInstance {
		return nil, sourceConflict()
	}
	raw, e = privatefile.Read(filepath.Join(root, "provisioning", handoverHash([]byte(h.Account))+".json"), 4096)
	if e != nil {
		return nil, e
	}
	var intent struct {
		Schema  int    `json:"schema_version"`
		Account string `json:"account_id"`
		Status  string `json:"status"`
		Source  string `json:"migration_source_sha256"`
	}
	if json.Unmarshal(raw, &intent) != nil || intent.Schema != 1 || intent.Account != h.Account || intent.Status != "prepared" || intent.Source != h.Original.IdentitySHA256 {
		return nil, sourceConflict()
	}
	cipher, e := secrets.Load(filepath.Join(root, "accounts", handoverHash([]byte(h.Account)), "access"))
	if e != nil {
		return nil, e
	}
	domain, e := cipher.SourceImportDomain()
	if e != nil || domain != h.SourceKeyDomain {
		return nil, sourceConflict()
	}
	s.account, e = identity.ReadWorkspaceAccount(ctx, filepath.Join(root, "identity"), h.Account)
	if e != nil {
		return nil, e
	}
	if e = s.Check(ctx); e != nil {
		s.Close()
		return nil, e
	}
	return s, nil
}
func (s *historySource) Check(ctx context.Context) error {
	if s == nil || s.account == nil {
		return sourceConflict()
	}
	for relative, want := range s.pins {
		raw, e := privatefile.Read(filepath.Join(s.root, relative), 128<<10)
		if e != nil || handoverHash(raw) != want {
			return sourceConflict()
		}
	}
	digest, e := tenants.SourceAuthorizationDigest(s.root)
	if e != nil || digest != s.handover.Original.IdentitySHA256 {
		return sourceConflict()
	}
	return s.account.Check(ctx)
}
func (s *historySource) Close() {
	if s != nil && s.account != nil {
		s.account.Close()
		s.account = nil
	}
}
