package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func rootFor(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}
func TestDaemonProcess(t *testing.T) {
	if os.Getenv("FPL_TEST_DAEMON") != "1" {
		return
	}
	root := os.Getenv("FPL_TEST_DAEMON_ROOT")
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	control, err := Publish(root, "http://"+listener.Addr().String(), Identity{"synthetic-daemon", "instance"}, "test", func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	hooks := Hooks{PrepareStop: func(context.Context, string) error { return nil }, Stop: cancel}
	if raw := os.Getenv("FPL_TEST_DAEMON_OWNER"); raw != "" {
		pid, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatal(err)
		}
		go control.WatchOwner(ctx, pid, hooks, func(err error) { t.Error(err) })
	}
	if err = lifecycle.Serve(ctx, listener, control.Handler(http.NotFoundHandler(), hooks)); err != nil {
		t.Fatal(err)
	}
}
func TestDaemonStopsAfterItsRealDevelopmentOwnerExits(t *testing.T) {
	root := rootFor(t)
	owner := exec.Command(os.Args[0], "-test.run=^TestOwnerProcess$")
	owner.Env = append(os.Environ(), "FPL_TEST_OWNER_PROCESS=1")
	input, err := owner.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { input.Close(); owner.Wait() })
	id := Identity{"synthetic-daemon", "instance"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, err := Start(ctx, StartOptions{Root: root, Identity: id, Executable: os.Args[0], Args: []string{"-test.run=^TestDaemonProcess$"},
		Env: append(os.Environ(), "FPL_TEST_DAEMON=1", "FPL_TEST_DAEMON_ROOT="+root, "FPL_TEST_DAEMON_OWNER="+strconv.Itoa(owner.Process.Pid))})
	if err != nil || !state.Running {
		t.Fatal(state, err)
	}
	t.Cleanup(func() { _, _ = Stop(context.Background(), root, id) })
	input.Close()
	if err := owner.Wait(); err != nil {
		t.Fatal(err)
	}
	for {
		state, err = Status(ctx, root, id)
		if err == nil && !state.Running {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("backend survived owner exit", state, err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(root, recordName)); !os.IsNotExist(err) {
		t.Fatal("dead service record retained", err)
	}
}
func TestOwnerProcess(t *testing.T) {
	if os.Getenv("FPL_TEST_OWNER_PROCESS") == "1" {
		var buffer [1]byte
		_, _ = os.Stdin.Read(buffer[:])
	}
}
func TestConcurrentStartsReuseOwnedProcessAndStopWithoutPIDSignals(t *testing.T) {
	root := rootFor(t)
	id := Identity{"synthetic-daemon", "instance"}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	env := append(os.Environ(), "FPL_TEST_DAEMON=1", "FPL_TEST_DAEMON_ROOT="+root)
	options := StartOptions{Root: root, Identity: id, Executable: os.Args[0], Args: []string{"-test.run=^TestDaemonProcess$"}, Env: env}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = Stop(ctx, root, id)
	})
	var wg sync.WaitGroup
	states := make(chan State, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); state, err := Start(ctx, options); states <- state; errs <- err }()
	}
	wg.Wait()
	close(states)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var first State
	for state := range states {
		if !state.Running || !state.Ready || state.PID == os.Getpid() {
			t.Fatal(state)
		}
		if first.PID != 0 && (state.PID != first.PID || state.Boot != first.Boot) {
			t.Fatal("duplicate daemon", first, state)
		}
		first = state
	}
	if state, err := Status(ctx, root, id); err != nil || state.Boot != first.Boot {
		t.Fatal(state, err)
	}
	r, err := load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*record){func(r *record) { r.Secret = "wrong-secret" }, func(r *record) { r.Boot = "wrong-boot" }, func(r *record) { r.RootSHA256 = "wrong-root" }, func(r *record) { r.Service = "other" }} {
		forged := r
		change(&forged)
		if _, err = call(ctx, forged, "stop"); err == nil {
			t.Fatal("forged control stopped service")
		}
	}
	if state, err := Status(ctx, root, id); err != nil || !state.Ready {
		t.Fatal("forged request disrupted service", state, err)
	}
	encoded, _ := json.Marshal(first)
	if strings.Contains(string(encoded), r.Secret) || strings.Contains(string(encoded), "control_secret") {
		t.Fatal("status leaked control credential")
	}
	if state, err := Stop(ctx, root, id); err != nil || state.Running {
		t.Fatal(state, err)
	}
	if _, err = os.Stat(filepath.Join(root, recordName)); !os.IsNotExist(err) {
		t.Fatal("control record retained", err)
	}
	second, err := Start(ctx, options)
	if err != nil || second.Boot == first.Boot {
		t.Fatal("restart reused old boot", second, err)
	}
	if _, err = Stop(ctx, root, id); err != nil {
		t.Fatal(err)
	}
}
func TestMissingOrUnmanagedStateNeverCreatesOrStopsData(t *testing.T) {
	root := rootFor(t)
	ctx := context.Background()
	id := Identity{"service", "instance"}
	state, err := Status(ctx, root, id)
	if err != nil || state.Running {
		t.Fatal(state, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("status created files", entries, err)
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Status(ctx, root, id); err == nil {
		t.Fatal("held unregistered lock considered stopped")
	}
	if _, err = Stop(ctx, root, id); err == nil {
		t.Fatal("unmanaged process accepted for stop")
	}
	lock.Close()
	if err = os.WriteFile(filepath.Join(root, recordName), []byte(`{"schema_version":999}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Status(ctx, root, id); err == nil {
		t.Fatal("corrupt control record replaced")
	}
	if _, err = Status(ctx, filepath.Join(root, "missing"), id); err == nil {
		t.Fatal("missing root accepted")
	}
	if _, err = os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
		t.Fatal("missing storage created")
	}
}
func TestStopDiscardCallsExplicitHookBeforeBarrier(t *testing.T) {
	root := rootFor(t)
	ctx := context.Background()
	id := Identity{"service", "instance"}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c, err := Publish(root, "http://"+listener.Addr().String(), id, "test", func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	discarded, prepared, stopped := false, false, false
	server := http.Server{Handler: c.Handler(http.NotFoundHandler(), Hooks{
		DiscardSaves: func(context.Context, string) error { discarded = true; return nil },
		PrepareStop: func(context.Context, string) error {
			if !discarded {
				return fault.New(409, "editor_not_saved", "仍有编辑窗口未保存")
			}
			prepared = true
			return nil
		},
		Stop: func() { stopped = true },
	})}
	go server.Serve(listener)
	defer server.Close()
	if _, err := call(ctx, c.record, "stop", callOptions{Discard: true}); err != nil {
		t.Fatal(err)
	}
	if !discarded || !prepared || !stopped {
		t.Fatal("discard stop bypassed the explicit hook sequence", discarded, prepared, stopped)
	}
}

func TestStopBarrierFailureRetainsProcessAndSecretRejectsBrowser(t *testing.T) {
	root := rootFor(t)
	ctx := context.Background()
	id := Identity{"service", "instance"}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c, err := Publish(root, "http://"+listener.Addr().String(), id, "test", func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	stopped := false
	server := http.Server{Handler: c.Handler(http.NotFoundHandler(), Hooks{PrepareStop: func(context.Context, string) error {
		return fault.New(409, "editor_not_saved", "仍有编辑窗口未保存")
	}, Stop: func() { stopped = true }, Resume: func(context.Context) error { return nil }})}
	go server.Serve(listener)
	defer server.Close()
	_, err = Stop(ctx, root, id)
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != "editor_not_saved" || stopped {
		t.Fatal(err, stopped)
	}
	if state, err := Status(ctx, root, id); err != nil || !state.Running {
		t.Fatal(state, err)
	}
	if state, err := Resume(ctx, root, id); err != nil || !state.Running || stopped {
		t.Fatal("explicit resume disrupted service", state, err)
	}
	data, _ := json.Marshal(command{Action: "status", Boot: c.record.Boot, RootSHA256: c.record.RootSHA256, Service: id.Service, Instance: id.Instance})
	req, _ := http.NewRequest("POST", c.record.Origin+controlPath, strings.NewReader(string(data)))
	req.Header.Set("Authorization", "Bearer "+c.record.Secret)
	req.Header.Set("Origin", c.record.Origin)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("browser accepted owner-only control", res.StatusCode)
	}
	old := c.record
	old.Boot = "later-boot"
	if err = privatefile.JSON(filepath.Join(root, recordName), old); err != nil {
		t.Fatal(err)
	}
	if err = c.Close(); err == nil {
		t.Fatal("deleted different boot record")
	}
	privatefile.JSON(filepath.Join(root, recordName), c.record)
}
