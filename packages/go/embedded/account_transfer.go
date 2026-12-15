package embedded

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"path/filepath"
)

// VerifyTransferSource validates the immutable installation and public history
// before a separate account can receive the application's current business data.
func (Provider) VerifyTransferSource(ctx context.Context, c apphost.EmbeddedConfig) (string, error) {
	w, err := read(c)
	if err != nil {
		return "", err
	}
	h, err := verifyHandover(ctx, c, w)
	if err != nil {
		return "", err
	}
	history, err := verifyPublicHistory(ctx, c, w, *h)
	if err != nil {
		return "", err
	}
	if history == nil {
		return "", sourceConflict()
	}
	return w.SourceHandoverSHA256, nil
}

// MaterializeTransferOriginals detaches current asset rows from the source
// account without changing the source's sealed index or its historical files.
func (p Provider) MaterializeTransferOriginals(ctx context.Context, c apphost.EmbeddedConfig, store *assets.Store, ids []string) error {
	w, err := read(c)
	if err != nil {
		return err
	}
	h, err := verifyHandover(ctx, c, w)
	if err != nil {
		return err
	}
	if _, err = p.VerifyTransferSource(ctx, c); err != nil {
		return err
	}
	fresh := handoverFresh(c, w, *h)
	originals, err := sourceoriginals.OpenIndependent(ctx, filepath.Join(c.Root, "originals"), h.Originals.IndexSHA256, h.Account, h.Application, h.ProviderSHA256, fresh)
	if err != nil {
		return err
	}
	scope := sourceoriginals.Scope{AccountID: h.Account, Application: h.Application, Authorize: fresh}
	for _, id := range ids {
		original, err := originals.Open(ctx, scope, id)
		if err != nil {
			return err
		}
		err = store.MaterializeOriginal(ctx, h.Account, id, original.File, original.Metadata.SHA256)
		original.File.Close()
		if err != nil {
			return err
		}
		if err = original.Revalidate(ctx); err != nil {
			return err
		}
	}
	_, err = p.VerifyTransferSource(ctx, c)
	return err
}
