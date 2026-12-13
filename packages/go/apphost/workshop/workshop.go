// Package workshop assembles the stores and background tasks of a provider.
package workshop

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
)

// Services owns the stores and background workers of one mounted provider.
// Register resources only during setup. Once serving, the host owns shutdown.
type Services struct {
	Business, Assets, Rendering *sql.DB
	// Drain runs before canceling a mounted service. An error lets the caller
	// retry without interrupting in-flight work. Failed setup never serves
	// requests and rolls back without invoking Drain.
	Drain func() error

	workers  context.Context
	cancel   context.CancelFunc
	start    []func()
	closers  []func() error
	mu       sync.Mutex
	closed   bool
	closeErr error
}

// Open opens existing databases through the provider's schema. It
// never initializes storage. The provider mounts its own services and routes.
func Open(ctx context.Context, r apphost.Runtime, business string,
	open func(context.Context, string, string) (*sql.DB, error),
	setup func(*Services) (http.Handler, error),
) (http.Handler, func() error, error) {
	w := &Services{}
	w.workers, w.cancel = context.WithCancel(context.Background())
	fail := func(cause error) (http.Handler, func() error, error) {
		if err := w.release(); err != nil {
			cause = errors.Join(cause, err)
		}
		return nil, nil, cause
	}
	openStore := func(service string) (*sql.DB, error) {
		db, err := open(ctx, r.Root, service)
		if err != nil {
			return nil, err
		}
		if db == nil {
			return nil, fmt.Errorf("missing workshop database %q", service)
		}
		w.OnClose(db.Close)
		return db, nil
	}
	var err error
	if w.Business, err = openStore(business); err != nil {
		return fail(err)
	}
	// A cold recovery can record a result without reserving a new operation.
	if err = operations.PrepareSession(ctx, w.Business); err != nil {
		return fail(err)
	}
	if w.Assets, err = openStore("assets"); err != nil {
		return fail(err)
	}
	if w.Rendering, err = openStore("rendering"); err != nil {
		return fail(err)
	}
	handler, err := setup(w)
	if err != nil {
		return fail(err)
	}
	if handler == nil {
		return fail(errors.New("workshop setup returned no handler"))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	for _, start := range w.start {
		start()
	}
	w.start = nil
	return handler, w.close, nil
}

// OnClose registers cleanup in reverse acquisition order. Workers and services
// registered later are stopped before their underlying stores are closed.
func (w *Services) OnClose(close func() error) { w.closers = append(w.closers, close) }

// WorkerContext lasts until shutdown passes the provider's drain check.
// An individual request or the end of setup must not cancel these workers.
func (w *Services) WorkerContext() context.Context { return w.workers }

// AddWorkers schedules a group after successful setup. Register its join
// alongside the services so they stay open until their workers have exited.
func (w *Services) AddWorkers(run ...func(context.Context)) {
	var jobs sync.WaitGroup
	w.start = append(w.start, func() {
		for _, task := range run {
			jobs.Go(func() { task(w.workers) })
		}
	})
	w.OnClose(func() error { jobs.Wait(); return nil })
}

func (w *Services) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	if w.Drain != nil {
		if err := w.Drain(); err != nil {
			return err
		}
	}
	w.closeErr = w.release()
	w.closed = true
	return w.closeErr
}

func (w *Services) release() error {
	w.cancel()
	var failures []error
	for i := len(w.closers) - 1; i >= 0; i-- {
		if err := w.closers[i](); err != nil {
			failures = append(failures, err)
		}
	}
	w.closers = nil
	return errors.Join(failures...)
}
