package codeagents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type probeFunc func(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error)

func (p probeFunc) Available() bool { return true }
func (p probeFunc) Catalog(ctx context.Context, s map[string]json.RawMessage, r, h string, d, m bool) (protocol.CodeAgentCatalog, error) {
	return p(ctx, s, r, h, d, m)
}
func runtimeFixture(t *testing.T, p Probe) (*Runtime, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = Initialize(root, "synthetic-core-instance"); err != nil {
		t.Fatal(err)
	}
	r, err := Open(root, "synthetic-core-instance", p)
	if err != nil {
		t.Fatal(err)
	}
	return r, root
}
func readyCatalog() protocol.CodeAgentCatalog {
	out := Unavailable()
	for i := range out.Items {
		out.Items[i].Executable = "/private/synthetic-cli"
		out.Items[i].Available = true
		out.Items[i].Status = "ready"
	}
	return out
}
func TestSettingsMissingAndOwnershipNeverBecomeDefaults(t *testing.T) {
	r, root := runtimeFixture(t, nil)
	if _, err := Open(root, "another-instance", nil); err == nil {
		t.Fatal("adopted another instance")
	}
	if err := os.Remove(filepath.Join(r.root, "config.json")); err != nil {
		t.Fatal(err)
	}
	if err := Upgrade(root, r.instance, true); err == nil {
		t.Fatal("recreated established settings")
	}
	if _, err := r.Catalog(context.Background(), "", true, false); err == nil {
		t.Fatal("missing settings became empty catalog")
	}
}
func TestCatalogPreservesConfigurationAndRedactsPaths(t *testing.T) {
	var detected bool
	r, _ := runtimeFixture(t, probeFunc(func(_ context.Context, s map[string]json.RawMessage, _, _ string, d, m bool) (protocol.CodeAgentCatalog, error) {
		detected = d
		if string(s["fpl_code_agents_codex_enabled"]) != "true" {
			t.Fatal("lost configured enable value")
		}
		return readyCatalog(), nil
	}))
	c, _ := r.Snapshot()
	c.Settings["fpl_code_agents_codex_enabled"] = json.RawMessage("true")
	c.Settings["fpl_code_agents_codex_executable"] = json.RawMessage(`"/private/configured-codex"`)
	if err := r.save(c); err != nil {
		t.Fatal(err)
	}
	out, err := r.Catalog(context.Background(), "", false, true)
	if err != nil || detected || out.CanEnable || out.Items[0].Executable != "" {
		t.Fatal(out, err)
	}
	out, err = r.Catalog(context.Background(), "", true, true)
	if err != nil || !detected || !out.CanEnable || out.Items[0].Executable == "" {
		t.Fatal(out, err)
	}
	after, _ := r.Snapshot()
	if after.Revision != 1 || string(after.Settings["fpl_code_agents_codex_executable"]) != `"/private/configured-codex"` {
		t.Fatal("probe rewrote settings")
	}
	if _, err = r.Catalog(context.Background(), "bad model\n", true, true); err == nil {
		t.Fatal("invalid model admitted")
	}
}
func TestEnableRechecksAuthorityAndDoesNotHoldLockDuringProbe(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	r, _ := runtimeFixture(t, probeFunc(func(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error) {
		close(entered)
		<-release
		return readyCatalog(), nil
	}))
	calls := 0
	denied := errors.New("revoked during external probe")
	done := make(chan error, 1)
	go func() {
		done <- r.Enable(context.Background(), "codex", func(context.Context) error {
			calls++
			if calls == 2 {
				return denied
			}
			return nil
		})
	}()
	<-entered
	c, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	} // The probe must not hold the settings lock.
	close(release)
	if err = <-done; !errors.Is(err, denied) {
		t.Fatal(err)
	}
	after, _ := r.Snapshot()
	if after.Revision != c.Revision || string(after.Settings["fpl_code_agents_codex_enabled"]) != "false" {
		t.Fatal("late revocation still enabled")
	}
}
func TestConcurrentEnableUsesCASAndPreservesOtherFields(t *testing.T) {
	var mu sync.Mutex
	count := 0
	release := make(chan struct{})
	r, _ := runtimeFixture(t, probeFunc(func(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error) {
		mu.Lock()
		count++
		if count == 2 {
			close(release)
		}
		mu.Unlock()
		<-release
		return readyCatalog(), nil
	}))
	results := make(chan error, 2)
	for _, id := range []string{"codex", "pi"} {
		go func(id string) {
			results <- r.Enable(context.Background(), id, func(context.Context) error { return nil })
		}(id)
	}
	successes, conflicts := 0, 0
	for range 2 {
		err := <-results
		var e *fault.Error
		if err == nil {
			successes++
		} else if errors.As(err, &e) && e.Code == "revision_conflict" {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatal(successes, conflicts)
	}
	c, _ := r.Snapshot()
	if c.Revision != 1 {
		t.Fatal(c.Revision)
	}
}
func TestUpgradeRejectsUnownedPartialDirectoryAndRecoversOwnIntent(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	dir := filepath.Join(root, "agent-runtime")
	os.Mkdir(dir, 0700)
	if err := Upgrade(root, "core-one", false); err == nil {
		t.Fatal("adopted unknown partial directory")
	}
	os.Remove(dir)
	if err := Upgrade(root, "core-one", false); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, "core-one", nil); err != nil {
		t.Fatal(err)
	}
	if err := Upgrade(root, "core-two", false); err == nil {
		t.Fatal("cross-instance upgrade")
	}
}
