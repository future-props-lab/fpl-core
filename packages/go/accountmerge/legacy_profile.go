package accountmerge

import (
	"context"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"os"
	"path/filepath"
)

// RehearseLegacyCapabilities validates ordinary capabilities in a disposable
// new profile. It cannot publish an identity link or install a new root.
func RehearseLegacyCapabilities(ctx context.Context, sourceCore, app string) (Report, error) {
	var report Report
	target, err := os.MkdirTemp(filepath.Dir(sourceCore), ".legacy-profile-rehearsal-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(target)
	if err = tenants.InitializeProfile(ctx, target, "isolated-legacy-rehearsal"); err != nil {
		return report, err
	}
	err = mergeLegacyCapabilities(ctx, sourceCore, target, app, &report)
	return report, err
}

func mergeLegacyCapabilities(ctx context.Context, sourceCore, target, app string, report *Report) error {
	var err error
	if err = mergeCatalog(ctx, sourceCore, target, app, report); err != nil {
		return err
	}
	snapshot, err := integrationstorage.ReadOrdinaryWorkspace(ctx, filepath.Join(sourceCore, "integrations"))
	if err != nil {
		return err
	}
	defer snapshot.Close()
	dst, err := integrationstorage.Open(ctx, filepath.Join(target, "integrations"))
	if err != nil {
		return err
	}
	defer dst.Close()
	err = dst.CopyOrdinaryAccountDefinitions(ctx, snapshot)
	return err
}
