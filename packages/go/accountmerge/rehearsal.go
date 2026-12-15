package accountmerge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/embedded"
	"os"
	"path/filepath"
)

// RehearseLocal performs all validation and transformations on a disposable
// copy under a synthetic target. It never publishes the copy or returns a
// commit handle, and requires no remote password or access token.
func RehearseLocal(ctx context.Context, roots map[string]string, providers []Provider) (map[string]Report, error) {
	jobs, err := acquire(roots, providers)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, j := range jobs {
			j.close()
		}
	}()
	reports := map[string]Report{}
	target := principal{subject: "isolated-rehearsal-" + rand.Text(), name: "Migration rehearsal"}
	for _, j := range jobs {
		if err = j.prepare(ctx, principal{name: "本机所有者"}, target, "rehearsal-"+rand.Text()); err != nil {
			return nil, err
		}
		if err = verifyPreparedRuntime(ctx, j.stage, j.provider.App, target); err != nil {
			return nil, err
		}
		reports[j.provider.App] = j.report
	}
	return reports, nil
}

func verifyPreparedRuntime(ctx context.Context, stage, app string, target principal) error {
	var w struct{ Application struct{ CoreOrigin string } }
	raw, e := os.ReadFile(filepath.Join(stage, "core/embedded-workspace.json"))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(raw, &w); e != nil {
		return e
	}
	runtime, e := (embedded.Provider{}).Open(ctx, apphost.EmbeddedConfig{Root: filepath.Join(stage, "core"), ApplicationID: app, Origin: w.Application.CoreOrigin})
	if e != nil {
		return fmt.Errorf("restored runtime: %w", e)
	}
	if runtime.Federated == nil {
		runtime.Close()
		return fmt.Errorf("restored federation unavailable")
	}
	token, e := runtime.Federated.SignIn(ctx, target.subject, target.name, rand.Text()+rand.Text())
	closeErr := runtime.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	s, e := identity.Open(ctx, filepath.Join(stage, "core/identity"))
	if e != nil {
		return e
	}
	defer s.Close()
	return s.Revoke(ctx, token)
}
