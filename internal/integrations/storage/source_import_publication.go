package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const SourceImportPublicationName = "source-integration-publication.json"

type SourcePublicationBinding struct{ SourceOwner, TargetAccount, ManifestSHA256, IdentitySHA256 string }
type sourceIntegrationPublication struct {
	Version                                                                    int
	Binding                                                                    SourcePublicationBinding
	IntentSHA256, ArchiveSHA256, PlanSHA256, OriginalsSHA256, KeyDomain, Proof string
}

func publicationBytes(p sourceIntegrationPublication) []byte {
	p.Proof = ""
	b, _ := jsonio.Bytes(p)
	return b
}

// PublishSourceImport seals a verified component, while retaining the enclosing
// account's preparing barrier. It never executes migrated integrations.
func (m SourceAccountImporter) PublishSourceImport(ctx context.Context, q SourceReadRequest) error {
	p, sha, found, e := readSourceAccountIntent(ctx, m.Store.root, m.Reader.TargetCipher)
	if e != nil {
		return e
	}
	if !found {
		return ErrSourceIntegrations
	}
	expected, e := m.Reader.sourceBinding(ctx, q)
	if e != nil {
		return e
	}
	if expected != SourceImportBinding(p.Body.Binding) {
		return ErrSourceIntegrations
	}
	if e = m.Reader.checkSourceBinding(ctx, SourceImportBinding(p.Body.Binding)); e != nil {
		return e
	}
	done, e := readSourceAccountSQLReceipt(ctx, m.Store.db, p, sha)
	if e != nil {
		return e
	}
	if !done {
		return ErrSourceIntegrations
	}
	if e = verifySourceAccountRows(ctx, m.Store.db, p); e != nil {
		return e
	}
	originals := ""
	if p.Body.Summary.SkillVersions > 0 {
		if e = m.verifySourceSkillOriginals(ctx, q, p, sha); e != nil {
			return e
		}
		plan, e := m.sourceSkillSelection(ctx, q, p, sha)
		if e != nil {
			return e
		}
		originals = sourceImportHash(sourceSkillPlanBody(plan))
	}
	b := p.Body.Binding
	want := sourceIntegrationPublication{Version: 1, Binding: SourcePublicationBinding{b.SourceOwner, b.TargetAccount, b.ManifestSHA256, b.IdentitySHA256}, IntentSHA256: sha, ArchiveSHA256: p.Body.ArchiveSHA256, PlanSHA256: p.Body.Summary.PlanSHA256, OriginalsSHA256: originals, KeyDomain: b.TargetKeyDomain}
	path := filepath.Join(m.Store.root, SourceImportPublicationName)
	if _, e = os.Lstat(path); e == nil {
		ready, e := m.Store.VerifySourceImportPublication(ctx, m.Reader.TargetCipher, want.Binding)
		if e != nil {
			return e
		}
		if !ready {
			return ErrSourceIntegrations
		}
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	want.Proof, e = m.Reader.TargetCipher.Encrypt("FPL-SOURCE-INTEGRATIONS-PUBLISHED-v1:" + sourceImportHash(publicationBytes(want)))
	if e != nil {
		return e
	}
	root, e := openSourceMaintenanceRoot(m.Store.root)
	if e != nil {
		return e
	}
	defer root.Close()
	raw, e := jsonio.Bytes(want)
	if e != nil {
		return e
	}
	if e = m.Reader.checkSourceBinding(ctx, SourceImportBinding(b)); e != nil {
		return e
	}
	if e = sourceMaintenanceWriteExclusive(root, SourceImportPublicationName, raw); e != nil {
		return e
	}
	ready, e := m.Store.VerifySourceImportPublication(ctx, m.Reader.TargetCipher, want.Binding)
	if e != nil {
		return e
	}
	if !ready {
		return ErrSourceIntegrations
	}
	return nil
}

// VerifySourceImportPublication verifies immutable completion evidence, not
// current editable rows. Normal edits and intentional version deletion after
// publication must not invalidate the rest of the account on the next boot.
func (s *Store) VerifySourceImportPublication(ctx context.Context, cipher *secrets.Cipher, binding SourcePublicationBinding) (bool, error) {
	raw, e := privatefile.Read(filepath.Join(s.root, SourceImportPublicationName), 64<<10)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	var pub sourceIntegrationPublication
	if json.Unmarshal(raw, &pub) != nil || pub.Version != 1 || pub.Binding != binding {
		return false, ErrSourceIntegrations
	}
	plain, e := cipher.Decrypt(pub.Proof)
	if e != nil || plain != "FPL-SOURCE-INTEGRATIONS-PUBLISHED-v1:"+sourceImportHash(publicationBytes(pub)) {
		return false, ErrSourceIntegrations
	}
	p, sha, found, e := readSourceAccountIntent(ctx, s.root, cipher)
	if e != nil {
		return false, e
	}
	if !found {
		return false, ErrSourceIntegrations
	}
	b := p.Body.Binding
	if pub.KeyDomain != b.TargetKeyDomain || pub.IntentSHA256 != sha || pub.ArchiveSHA256 != p.Body.ArchiveSHA256 || pub.PlanSHA256 != p.Body.Summary.PlanSHA256 || binding != (SourcePublicationBinding{b.SourceOwner, b.TargetAccount, b.ManifestSHA256, b.IdentitySHA256}) {
		return false, ErrSourceIntegrations
	}
	if p.Body.Summary.SkillVersions > 0 {
		dir, e := openSourceMaintenanceRoot(s.root)
		if e != nil {
			return false, e
		}
		defer dir.Close()
		child, e := sourceMaintenanceChild(dir, sourceAccountIntentDirectory)
		if e != nil {
			return false, e
		}
		defer child.Close()
		file, e := sourceMaintenanceOpen(child, sourceSkillPlanName, 16<<20)
		if e != nil {
			return false, e
		}
		defer file.Close()
		var plan sourceSkillPlan
		if json.NewDecoder(file).Decode(&plan) != nil {
			return false, ErrSourceIntegrations
		}
		proof, e := cipher.Decrypt(plan.Proof)
		if e != nil || plan.IntentSHA256 != sha || proof != "FPL-SOURCE-SKILL-ORIGINALS-v1:"+sourceImportHash(sourceSkillPlanBody(plan)) || sourceImportHash(sourceSkillPlanBody(plan)) != pub.OriginalsSHA256 {
			return false, ErrSourceIntegrations
		}
	} else if pub.OriginalsSHA256 != "" {
		return false, ErrSourceIntegrations
	}
	canonical, _ := jsonio.Bytes(pub)
	if !reflect.DeepEqual(canonical, raw) {
		return false, ErrSourceIntegrations
	}
	return readSourceAccountSQLReceipt(ctx, s.db, p, sha)
}
