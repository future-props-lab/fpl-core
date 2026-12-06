package apphost

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

var ErrPausedInstallation = errors.New("停服应用安装绑定未确认")

// PausedInstallation is borrowed only inside WithPausedInstallation. It proves
// stopped ownership, never readiness, migrated content or execution authority.
type PausedInstallation struct {
	ApplicationID, Instance, AccountID, CoreOrigin, ApplicationOrigin string
	check                                                             func(context.Context) error
}

func (PausedInstallation) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private paused application]")
}
func (PausedInstallation) MarshalJSON() ([]byte, error) { return nil, ErrPausedInstallation }
func (p PausedInstallation) Check(ctx context.Context) error {
	if p.check == nil {
		return ErrPausedInstallation
	}
	return p.check(ctx)
}

// WithPausedInstallation owns the ordinary application lifecycle lock. Its
// callback may perform only explicit provider-owned offline maintenance. It
// never initializes a root or clears the storage pause on success or failure.
func WithPausedInstallation(ctx context.Context, root, application string, fn func(PausedInstallation) error) error {
	return withPausedInstallation(ctx, root, application, fn, nil)
}

func withPausedInstallation(ctx context.Context, root, application string, fn func(PausedInstallation) error, finish func(PausedInstallation) error) error {
	if fn == nil {
		return ErrPausedInstallation
	}
	owner, err := (Definition{ApplicationID: application}).ownedForMaintenance(root)
	if err != nil || !owner.Bound {
		return ErrPausedInstallation
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	binding, err := readInstallation(root)
	if err != nil || binding.ApplicationID != application {
		return ErrPausedInstallation
	}
	names := []string{"go-owner.json", "identity.json", "go-installation.json", ".storage-paused"}
	pins := map[string][32]byte{}
	for _, name := range names {
		raw, err := privatefile.Read(filepath.Join(root, name), 16<<10)
		if err != nil || len(raw) == 0 {
			return ErrPausedInstallation
		}
		pins[name] = sha256.Sum256(raw)
	}
	identity, err := readIdentity(filepath.Join(root, "identity.json"), application)
	if err != nil || identity.Origin != binding.CoreOrigin || len(identity.OwnerAliases) != 0 {
		return ErrPausedInstallation
	}
	var active atomic.Bool
	active.Store(true)
	defer active.Store(false)
	p := PausedInstallation{ApplicationID: application, Instance: owner.Instance, AccountID: binding.AccountID, CoreOrigin: binding.CoreOrigin, ApplicationOrigin: binding.ApplicationOrigin}
	p.check = func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !active.Load() {
			return ErrPausedInstallation
		}
		current, err := (Definition{ApplicationID: application}).ownedForMaintenance(root)
		if err != nil || current != owner {
			return ErrPausedInstallation
		}
		for _, name := range names {
			raw, err := privatefile.Read(filepath.Join(root, name), 16<<10)
			if err != nil || sha256.Sum256(raw) != pins[name] {
				return ErrPausedInstallation
			}
		}
		return nil
	}
	if err = p.Check(ctx); err != nil {
		return err
	}
	err = fn(p)
	if err = errors.Join(err, p.Check(ctx)); err != nil {
		return err
	}
	if finish != nil {
		return finish(p)
	}
	return nil
}
