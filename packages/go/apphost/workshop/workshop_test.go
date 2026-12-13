package workshop

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	_ "modernc.org/sqlite"
)

type workshopFixture struct {
	t      *testing.T
	failAt string
	opened []string
	stores []*sql.DB
}

func (f *workshopFixture) open(ctx context.Context, root, service string) (*sql.DB, error) {
	if root != "owned-root" || ctx.Err() != nil {
		f.t.Fatal(root, ctx.Err())
	}
	f.opened = append(f.opened, service)
	if f.failAt == service {
		return nil, errors.New(service)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	f.stores = append(f.stores, db)
	f.t.Cleanup(func() { _ = db.Close() })
	if f.failAt != "connection policy" {
		db.SetMaxOpenConns(1)
	}
	return db, nil
}

func (f *workshopFixture) checkStores(open bool) {
	f.t.Helper()
	for i, db := range f.stores {
		if err := db.Ping(); (err == nil) != open {
			f.t.Errorf("store %d open=%t, ping=%v", i, open, err)
		}
	}
}

func TestWorkshopStopsAtFirstUnavailableStore(t *testing.T) {
	for _, tc := range []struct {
		stage string
		calls []string
	}{
		{"business", []string{"business"}},
		{"connection policy", []string{"business"}},
		{"assets", []string{"business", "assets"}},
		{"rendering", []string{"business", "assets", "rendering"}},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			f := workshopFixture{t: t, failAt: tc.stage}
			h, closeApp, err := Open(t.Context(), apphost.Runtime{Root: "owned-root"}, "business", f.open, func(*Services) (http.Handler, error) {
				t.Fatal("setup started without its stores")
				return nil, nil
			})
			if h != nil || closeApp != nil || err == nil || !slices.Equal(f.opened, tc.calls) {
				t.Fatal(f.opened, err)
			}
			f.checkStores(false)
		})
	}
}

func TestWorkshopRollsBackIncompleteSetup(t *testing.T) {
	for _, setupErr := range []error{nil, errors.New("invalid route")} {
		f := workshopFixture{t: t}
		closeErr := errors.New("cleanup")
		var worker context.Context
		h, closeApp, err := Open(t.Context(), apphost.Runtime{Root: "owned-root"}, "business", f.open, func(w *Services) (http.Handler, error) {
			worker = w.WorkerContext()
			w.AddWorkers(func(context.Context) { t.Error("worker ran during failed setup") })
			w.OnClose(func() error { f.checkStores(true); return closeErr })
			w.Drain = func() error { t.Error("cannot drain a service before it accepts work"); return errors.New("drain") }
			return nil, setupErr
		})
		if h != nil || closeApp != nil || !errors.Is(err, closeErr) || setupErr != nil && !errors.Is(err, setupErr) || worker == nil || worker.Err() != context.Canceled {
			t.Errorf("setup=%v close=%v worker=%v", setupErr, err, worker)
		}
		f.checkStores(false)
	}
}

func TestWorkshopDrainPrecedesWorkerCancellationAndReverseClose(t *testing.T) {
	f := workshopFixture{t: t}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var worker context.Context
	var calls []string
	busy, first, second := errors.New("busy"), errors.New("first"), errors.New("second")
	done := make(chan struct{})
	h, closeApp, err := Open(ctx, apphost.Runtime{Root: "owned-root"}, "business", f.open, func(w *Services) (http.Handler, error) {
		if w.Business != f.stores[0] || w.Assets != f.stores[1] || w.Rendering != f.stores[2] {
			t.Fatal("incorrect store order")
		}
		var mode int
		if err := w.Business.QueryRow("PRAGMA temp_store").Scan(&mode); err != nil || mode != 2 {
			t.Fatal("recovery would start without session storage", mode, err)
		}
		worker = w.WorkerContext()
		w.OnClose(func() error {
			select {
			case <-done:
			default:
				t.Error("closed service before joining worker")
			}
			f.checkStores(true)
			calls = append(calls, "service")
			return first
		})
		w.AddWorkers(func(ctx context.Context) { <-ctx.Done(); f.checkStores(true); close(done) })
		w.OnClose(func() error {
			if worker.Err() != context.Canceled {
				t.Error("workers were not signaled")
			}
			calls = append(calls, "jobs")
			return second
		})
		w.Drain = func() error {
			f.checkStores(true)
			if worker.Err() != nil {
				t.Error("canceled before drain")
			}
			calls = append(calls, "drain")
			if len(calls) == 1 {
				return busy
			}
			return nil
		}
		return http.NewServeMux(), nil
	})
	if err != nil || h == nil || closeApp == nil {
		t.Fatal(err)
	}
	cancel()
	if err := closeApp(); !errors.Is(err, busy) || worker.Err() != nil || !slices.Equal(calls, []string{"drain"}) {
		t.Fatal("failed drain tore down service", err, calls)
	}
	f.checkStores(true)
	var callers sync.WaitGroup
	for range 5 {
		callers.Go(func() {
			if err := closeApp(); !errors.Is(err, first) || !errors.Is(err, second) {
				t.Errorf("lost close failure %v", err)
			}
		})
	}
	callers.Wait()
	if !slices.Equal(calls, []string{"drain", "drain", "jobs", "service"}) {
		t.Fatal(calls)
	}
	f.checkStores(false)
}

func TestWorkshopCancellationDuringSetupStopsPendingWorkers(t *testing.T) {
	f := workshopFixture{t: t}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h, closeApp, err := Open(ctx, apphost.Runtime{Root: "owned-root"}, "business", f.open, func(w *Services) (http.Handler, error) {
		w.AddWorkers(func(context.Context) { t.Error("started after setup was canceled") })
		cancel()
		return http.NewServeMux(), nil
	})
	if h != nil || closeApp != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.checkStores(false)
}
