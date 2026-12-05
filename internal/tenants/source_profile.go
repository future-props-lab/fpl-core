package tenants

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// ErrSourceProfileInvalid is deliberately independent of account, path and key
// contents. A failed post-operation check does not prove a write rolled back:
// the importer must retain its own durable receipt and reconcile it offline.
var ErrSourceProfileInvalid = errors.New("停服迁入账户绑定不可核验")
var ErrSourceProfileBusy = errors.New("此迁入账户已有存储操作")

// SourceImportProfile is a stopped-only lease, not a Tenant or execution
// authority. It never initializes, upgrades, recovers jobs or releases a gate.
// Callers MUST NOT already hold this Core root's lifecycle lock. The callback's
// stores/cipher are borrowed and must not escape, be closed, start goroutines,
// or be used after the callback returns. Close must be called outside callbacks.
type SourceImportProfile struct {
	*sourceProfileState
}

type sourceProfileState struct {
	mu           sync.Mutex
	wg           sync.WaitGroup
	busy         bool
	closed       atomic.Bool
	invalid      atomic.Bool
	closeOnce    sync.Once
	closeErr     error
	checkMu      sync.Mutex
	root         string
	pins         []*sourceProfilePin
	lock         *lifecycle.Lock
	store        *taskstore.Store
	integrations *integrationstorage.Store
	cipher       *secrets.Cipher
}

func (SourceImportProfile) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private source import profile]")
}
func (SourceImportProfile) MarshalJSON() ([]byte, error) { return nil, ErrSourceProfileInvalid }

// OpenSourceImportProfile opens only an existing, migration-prepared account.
// Identity source SHA is an exact binding to the persistent preparing gate,
// not a caller-supplied authorization to adopt or activate existing storage.
func OpenSourceImportProfile(ctx context.Context, root, accountID, identitySourceSHA string) (_ *SourceImportProfile, resultErr error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if accountID == "" || len(accountID) > 4096 || strings.TrimSpace(accountID) != accountID || !sourceImportSHA(identitySourceSHA) {
		return nil, ErrSourceProfileInvalid
	}
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, ErrSourceProfileInvalid
	}
	p := &SourceImportProfile{sourceProfileState: &sourceProfileState{root: root}}
	defer func() {
		if resultErr != nil {
			p.Close()
		}
	}()
	if err = p.bindRoot(ctx); err != nil {
		return nil, err
	}
	// No root or profile is initialized by acquiring/opening these existing
	// components. Only their ordinary exclusive lock files may be created.
	p.lock, err = lifecycle.Acquire(root)
	if err != nil {
		return nil, ErrSourceProfileInvalid
	}
	if err = p.addPin(".service.lock", false, 0); err != nil {
		return nil, err
	}
	if err = p.bind(ctx, accountID, identitySourceSHA); err != nil {
		return nil, err
	}
	if err = p.CheckStaging(ctx); err != nil {
		return nil, err
	}
	profileRoot := filepath.Join(root, "accounts", key(accountID))
	p.store, err = taskstore.Open(ctx, filepath.Join(profileRoot, "state"))
	if err != nil {
		return nil, sourceProfileContextError(ctx)
	}
	if err = p.addPin(filepath.Join("accounts", key(accountID), "state", "worker.lock"), false, 0); err != nil {
		return nil, err
	}
	p.integrations, err = integrationstorage.Open(ctx, filepath.Join(profileRoot, "integrations"))
	if err != nil {
		return nil, sourceProfileContextError(ctx)
	}
	if err = p.CheckStaging(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

func sourceProfileContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrSourceProfileInvalid
}

// CheckStaging may be called repeatedly inside WithStores, including just
// before COMMIT. It performs no lifecycle acquisition, store write or recovery.
// Any change invalidates this handle permanently; it cannot adopt new markers.
func (p *SourceImportProfile) CheckStaging(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p.sourceProfileState == nil || p.closed.Load() || p.invalid.Load() {
		return ErrSourceProfileInvalid
	}
	p.checkMu.Lock()
	defer p.checkMu.Unlock()
	if p.closed.Load() || p.invalid.Load() || len(p.pins) == 0 {
		return ErrSourceProfileInvalid
	}
	if err := p.checkPins(ctx); err != nil {
		if errors.Is(err, ErrSourceProfileInvalid) {
			p.invalid.Store(true)
		}
		return err
	}
	return ctx.Err()
}

// WithStores serializes writes by rejecting a second in-flight callback. It
// checks the immutable staging binding before and after the callback, retaining
// both errors when a COMMIT and a later check have an uncertain outcome.
func (p *SourceImportProfile) WithStores(ctx context.Context, fn func(*taskstore.Store, *secrets.Cipher, *integrationstorage.Store) error) error {
	if p == nil || p.sourceProfileState == nil || fn == nil {
		return ErrSourceProfileInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		return ErrSourceProfileInvalid
	}
	if p.busy {
		p.mu.Unlock()
		return ErrSourceProfileBusy
	}
	p.busy = true
	p.wg.Add(1)
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.busy = false; p.mu.Unlock(); p.wg.Done() }()
	if err := p.CheckStaging(ctx); err != nil {
		return err
	}
	err := fn(p.store, p.cipher, p.integrations)
	return errors.Join(err, p.CheckStaging(ctx))
}

// Close waits for a borrowed short operation without holding its mutex. It
// never removes originals/markers or changes preparation/account status.
func (p *SourceImportProfile) Close() error {
	if p == nil || p.sourceProfileState == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		p.mu.Unlock()
		p.wg.Wait()
		p.checkMu.Lock()
		defer p.checkMu.Unlock()
		if p.integrations != nil {
			p.closeErr = errors.Join(p.closeErr, p.integrations.Close())
		}
		if p.store != nil {
			p.closeErr = errors.Join(p.closeErr, p.store.Close())
		}
		for _, pin := range p.pins {
			p.closeErr = errors.Join(p.closeErr, pin.file.Close())
		}
		if p.lock != nil {
			p.closeErr = errors.Join(p.closeErr, p.lock.Close())
		}
		p.cipher = nil
	})
	return p.closeErr
}
