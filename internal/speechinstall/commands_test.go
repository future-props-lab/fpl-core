package speechinstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInstallCommandChild(t *testing.T) {
	if os.Getenv("FPL_SYNTHETIC_INSTALL") != "1" {
		return
	}
	if os.Getenv("FPL_SYNTHETIC_HOST_SECRET") != "" {
		os.Exit(9)
	}
	mode := os.Getenv("FPL_SYNTHETIC_INSTALL_MODE")
	if mode == "wait" {
		os.WriteFile("child-started", []byte("started"), 0600)
		time.Sleep(time.Minute)
		os.Exit(4)
	}
	if mode == "failed" {
		os.Exit(7)
	}
	if mode == "flood" {
		fmt.Print(strings.Repeat("x", commandOutputLimit+1))
		os.Exit(0)
	}
	fmt.Print("confirmed")
	os.Exit(0)
}
func commandFixture(t *testing.T, mode string) (*Operation, commandSpec) {
	t.Helper()
	s := store(t)
	op, e := s.Begin(context.Background(), request(), scope())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { op.Close() })
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	return op, commandSpec{Step: "dependency_check", Executable: exe, Args: []string{"-test.run=^TestInstallCommandChild$"}, Env: []string{"FPL_SYNTHETIC_INSTALL=1", "FPL_SYNTHETIC_INSTALL_MODE=" + mode}, Timeout: 5 * time.Second, Check: func(context.Context) error { return nil }}
}
func TestActualOwnedCommandExitReceiptAndNoHostEnvironment(t *testing.T) {
	t.Setenv("FPL_SYNTHETIC_HOST_SECRET", "synthetic-not-real")
	op, spec := commandFixture(t, "")
	p, e := op.command(context.Background(), spec, scope())
	if e != nil || p.Phase != "confirmed" || !p.Attempted || p.ExitCode == nil || *p.ExitCode != 0 || p.OutputSHA256 != sha([]byte("confirmed")) {
		t.Fatalf("actual exit missing: %s %v", p.Phase, e)
	}
	raw, e := read(op.dir, "command-dependency_check.json")
	if e != nil {
		t.Fatal(e)
	}
	var saved commandProof
	if decode(raw, &saved) != nil || saved.Phase != "confirmed" {
		t.Fatal("no durable command proof")
	}
	if _, e = op.command(context.Background(), spec, scope()); e == nil {
		t.Fatal("command replayed")
	}
}
func TestCommandFailureCancellationAndBoundedOutput(t *testing.T) {
	for _, mode := range []string{"failed", "flood", "wait"} {
		t.Run(mode, func(t *testing.T) {
			op, spec := commandFixture(t, mode)
			if mode == "wait" {
				spec.Timeout = 100 * time.Millisecond
			}
			p, e := op.command(context.Background(), spec, scope())
			if e == nil {
				t.Fatal("unexpected success")
			}
			if mode == "failed" && p.Phase != "failed" {
				t.Fatal("known child failure lost")
			}
			if p.Phase == "confirmed" || p.OutputBytes > commandOutputLimit+1 {
				t.Fatal("unbounded/false proof")
			}
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("failed command cleared gate")
			}
		})
	}
}
func TestCommandLateAuthorityAndObserverRetainTrueExit(t *testing.T) {
	for _, mode := range []string{"authority", "observer", "before-start"} {
		t.Run(mode, func(t *testing.T) {
			op, spec := commandFixture(t, "")
			var revoked atomic.Bool
			sc := scope()
			sc.Check = func(context.Context) error {
				if revoked.Load() {
					return errors.New("revoked")
				}
				return nil
			}
			sc.Observe = func(o Observation) error {
				if mode == "before-start" {
					return errors.New("lost")
				}
				if strings.HasPrefix(o.Phase, "command_confirmed") {
					if mode == "observer" {
						return errors.New("lost")
					}
					revoked.Store(true)
				}
				return nil
			}
			p, e := op.command(context.Background(), spec, sc)
			if e == nil {
				t.Fatal("late failure ignored")
			}
			if mode == "before-start" {
				if p.Attempted {
					t.Fatal("started after lost issued observation")
				}
			} else {
				if p.Phase != "confirmed" || p.ExitCode == nil || *p.ExitCode != 0 {
					t.Fatal("true exit lost")
				}
				raw, e := read(op.dir, "command-dependency_check.json")
				var v commandProof
				if e != nil || json.Unmarshal(raw, &v) != nil || v.Phase != "confirmed" {
					t.Fatal("positive receipt lost")
				}
			}
		})
	}
}
func TestCommandCallbackCloseJoinsChildWithoutDeadlock(t *testing.T) {
	op, spec := commandFixture(t, "wait")
	sc := scope()
	sc.Check = func(context.Context) error {
		if _, e := os.Stat(filepath.Join(op.store.path, "operation-"+op.record.OperationID, "child-started")); e == nil {
			return op.Close()
		}
		return nil
	}
	start := time.Now()
	if _, e := op.command(context.Background(), spec, sc); e == nil {
		t.Fatal("closed operation accepted")
	}
	if time.Since(start) > 4*time.Second {
		t.Fatal("Close callback waited on itself")
	}
}
func TestDependencyPolicyRequiresExplicitSelection(t *testing.T) {
	if DependencyPolicy("").valid() || DependencyPolicy("automatic").valid() || !ApprovedOfflineCache.valid() || !SourcePinnedPyPI.valid() {
		t.Fatal("dependency policy silently defaults")
	}
}
