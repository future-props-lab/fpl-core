package accountmerge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func (j *job) prepareLegacy(ctx context.Context, source, target principal, operation string) error {
	p := j.provider
	if source.subject != "" || target.subject == "" || p.LegacyCopyDatabases == nil {
		return fmt.Errorf("legacy source requires local installation and verified target")
	}
	var local struct {
		Mode    string
		Account string `json:"account_id"`
	}
	raw, err := privatefile.Read(filepath.Join(j.root, "identity.json"), 64<<10)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &local) != nil || local.Mode != "embedded" || local.Account == "" {
		return fmt.Errorf("legacy local account unconfirmed")
	}
	var snapshot struct {
		Application string   `json:"application_id"`
		Primary     string   `json:"primary_account"`
		Authorized  []string `json:"authorized_accounts"`
	}
	raw, err = privatefile.Read(filepath.Join(j.root, "embedded-core/product-snapshot.json"), 64<<20)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.Primary != local.Account || snapshot.Application != strings.TrimPrefix(p.App, "dsh-") {
		return fmt.Errorf("legacy application or account mismatch")
	}
	authorized := false
	for _, id := range snapshot.Authorized {
		if id == local.Account {
			authorized = true
		}
	}
	if !authorized {
		return fmt.Errorf("legacy primary account not authorized")
	}
	var runtime struct {
		PID int `json:"pid"`
	}
	raw, err = privatefile.Read(filepath.Join(j.root, ".desktop-runtime.json"), 64<<10)
	if err == nil && json.Unmarshal(raw, &runtime) == nil && runtime.PID > 1 && syscall.Kill(runtime.PID, 0) == nil {
		return fmt.Errorf("legacy process is still alive")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	j.before, err = fingerprint(j.root)
	if err != nil {
		return err
	}
	sourceCopy, err := os.MkdirTemp(filepath.Dir(j.root), ".legacy-account-source-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(sourceCopy)
	if err = copySnapshot(j.root, sourceCopy); err != nil {
		return err
	}
	if sum, err := fingerprint(sourceCopy); err != nil || sum != j.before {
		return fmt.Errorf("legacy snapshot did not match source")
	}
	j.stage, err = os.MkdirTemp(filepath.Dir(j.root), ".fpl-account-stage-")
	if err != nil {
		return err
	}
	if err = os.Remove(j.stage); err != nil {
		return err
	}
	if err = p.LegacyInitializeRoot(ctx, j.stage); err != nil {
		return err
	}
	j.stagedLock, err = lifecycle.Acquire(j.stage)
	if err != nil {
		return err
	}
	var native struct {
		Application identity.LocalDesktopApplication
	}
	raw, err = privatefile.Read(filepath.Join(j.stage, "core/embedded-workspace.json"), 64<<10)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &native) != nil || native.Application.Application.ID != p.App {
		return fmt.Errorf("native target identity mismatch")
	}
	core := filepath.Join(j.stage, "core")
	store, err := identity.Open(ctx, filepath.Join(core, "identity"))
	if err != nil {
		return err
	}
	defer store.Close()
	from := native.Application.AccountID
	to, err := resolve(ctx, store, core, p.App, target)
	if err != nil {
		return err
	}
	if err = p.LegacyCopyDatabases(ctx, sourceCopy, j.stage, local.Account, from); err != nil {
		return err
	}
	for _, svc := range []string{p.Service, "assets", "rendering"} {
		if err = copyLegacyPayload(filepath.Join(sourceCopy, svc), filepath.Join(j.stage, svc), local.Account, from); err != nil {
			return err
		}
	}
	if p.PrepareTransfer != nil {
		if err = p.PrepareTransfer(ctx, j.stage, from, to); err != nil {
			return err
		}
	}
	if err = p.transfer(ctx, j.stage, from, to, &j.report); err != nil {
		return err
	}
	if err = p.verifyOriginals(ctx, j.stage, to); err != nil {
		return err
	}
	if err = mergeLegacyCapabilities(ctx, filepath.Join(sourceCopy, "embedded-core"), profilePath(core, to), p.App, &j.report); err != nil {
		return err
	}
	if err = store.SealTransferredAccount(ctx, from, to, p.App, j.before, operation, false); err != nil {
		return err
	}
	record := fmt.Sprintf("account-transfer-%x.json", sha256.Sum256([]byte(operation)))
	return privatefile.JSON(filepath.Join(j.stage, record), map[string]any{"application": p.App, "operation": operation, "at": time.Now().UTC(), "from": local.Account, "to": to, "legacy": true, "snapshot": j.before, "backup": filepath.Base(j.stage), "report": j.report})
}

func copyLegacyPayload(source, target, from, to string) error {
	return filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == source {
			return nil
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if rel == "service.db" || rel == "service.db-wal" || rel == "service.db-shm" || rel == ".service.lock" {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 1 && parts[0] == "accounts" && parts[1] == from {
			parts[1] = to
			rel = filepath.Join(parts...)
		}
		destination := filepath.Join(target, rel)
		if d.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("legacy payload contains a link or special file")
		}
		if _, err = os.Lstat(destination); !os.IsNotExist(err) {
			return fmt.Errorf("legacy payload target exists")
		}
		if err = cloneOriginal(path, destination); err != nil {
			return err
		}
		return nil
	})
}
