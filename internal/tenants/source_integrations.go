package tenants

import (
	"context"
	"errors"
	storage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"os"
	"path/filepath"
)

func (s *SourceVisualScope) openSourceIntegrations(ctx context.Context, cipher *secrets.Cipher) error {
	root := filepath.Join(s.root, "accounts", key(s.record.AccountID), "integrations")
	if _, e := os.Lstat(filepath.Join(root, storage.SourceImportPublicationName)); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return e
	}
	store, e := storage.Open(ctx, root)
	if e != nil {
		return e
	}
	defer store.Close()
	ready, e := store.VerifySourceImportPublication(ctx, cipher, storage.SourcePublicationBinding{SourceOwner: s.record.AccountID, TargetAccount: s.record.AccountID, ManifestSHA256: s.record.ManifestSHA256, IdentitySHA256: s.record.IdentitySHA256})
	if e != nil {
		return e
	}
	if !ready {
		return sourceImportInvalid()
	}
	for _, relative := range []string{storage.SourceImportPublicationName, ".source-integration-account-v1/frozen/intent.json", ".source-integration-account-v1/skill-originals.json"} {
		if relative == ".source-integration-account-v1/skill-originals.json" {
			if _, e := os.Lstat(filepath.Join(root, relative)); errors.Is(e, os.ErrNotExist) {
				continue
			} else if e != nil {
				return e
			}
		}
		limit := int64(96 << 20)
		pin, _, e := visualFilePin(filepath.Join(root, relative), limit)
		if e != nil {
			return e
		}
		s.pins = append(s.pins, pin)
	}
	s.integrationsReady = true
	return s.Check(ctx)
}
