// Package daemon supplies process control shared by independently owned Go
// providers. It owns no business data, initializes no stores and never kills
// a process from a saved PID. The provider supplies identity and stop barriers.
package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const recordName = "go-service.json"
const controlPath = "/__fpl_go/control"

type Identity struct {
	Service  string
	Instance string
}
type State struct {
	Schema     int    `json:"schema_version"`
	Service    string `json:"service"`
	Runtime    string `json:"runtime"`
	Instance   string `json:"instance"`
	Version    string `json:"version"`
	RootSHA256 string `json:"data_root_sha256"`
	Boot       string `json:"boot_id"`
	PID        int    `json:"pid"`
	Origin     string `json:"origin"`
	Running    bool   `json:"running"`
	Ready      bool   `json:"ready"`
}
type record struct {
	State
	Secret string `json:"control_secret"`
}
type Control struct {
	root      string
	record    record
	ready     func(context.Context) error
	commands  sync.Mutex
	preparing atomic.Bool
	stopping  atomic.Bool
}
type Hooks struct {
	PrepareStop func(context.Context, string) error
	// DiscardSaves is an explicit operator-authorized stop path. It releases
	// retained editor leases before PrepareStop runs; providers must record
	// the decision. Without it, stop never claims an unconfirmed save.
	DiscardSaves func(context.Context, string) error
	Resume       func(context.Context) error
	Stop         func()
}

func (c *Control) String() string { return c.record.String() }

func rootDigest(root string) string {
	v := sha256.Sum256([]byte(root))
	return hex.EncodeToString(v[:])
}
func validIdentity(id Identity) bool {
	return id.Service != "" && len(id.Service) <= 100 && id.Instance != "" && len(id.Instance) <= 200
}
func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port <= 65535 && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}

// Publish is called only while the provider holds lifecycle.Acquire(root),
// after it has checked its owner marker, stores and actual listening address.
func Publish(root, origin string, id Identity, version string, ready func(context.Context) error) (*Control, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	if !validIdentity(id) || !validOrigin(origin) || version == "" || ready == nil {
		return nil, fmt.Errorf("服务控制声明不完整")
	}
	c := &Control{root: root, ready: ready}
	c.record = record{State: State{Schema: 1, Service: id.Service, Runtime: "go", Instance: id.Instance, Version: version, RootSHA256: rootDigest(root), Boot: rand.Text() + rand.Text(), PID: os.Getpid(), Origin: origin, Running: true}, Secret: rand.Text() + rand.Text()}
	if err = privatefile.JSON(filepath.Join(root, recordName), c.record); err != nil {
		return nil, err
	}
	return c, nil
}
func load(root string, id Identity) (record, error) {
	var out record
	data, err := privatefile.Read(filepath.Join(root, recordName), 16<<10)
	if err != nil {
		return out, err
	}
	if json.Unmarshal(data, &out) != nil || out.Schema != 1 || out.Runtime != "go" || out.Service != id.Service || out.Instance != id.Instance || out.RootSHA256 != rootDigest(root) || len(out.Boot) < 32 || len(out.Secret) < 32 || out.PID < 1 || !validOrigin(out.Origin) || out.Version == "" {
		return out, fmt.Errorf("服务控制记录归属或格式不匹配")
	}
	return out, nil
}
func (c *Control) state(ctx context.Context) State {
	out := c.record.State
	out.Ready = !c.preparing.Load() && !c.stopping.Load() && c.ready(ctx) == nil
	return out
}

// Close removes only this boot's record. It cannot remove a later instance's
// control record, and never removes the provider's business files or locks.
func (c *Control) Close() error {
	r, err := load(c.root, Identity{c.record.Service, c.record.Instance})
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Boot != c.record.Boot || r.Secret != c.record.Secret {
		return fmt.Errorf("服务控制记录已属于另一实例")
	}
	if err = os.Remove(filepath.Join(c.root, recordName)); err != nil {
		return err
	}
	d, err := os.Open(c.root)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Handler exposes an owner-only control credential, not a browser endpoint.
// It must remain inside the provider's loopback Host/Origin boundary.
func (c *Control) Handler(next http.Handler, hooks Hooks) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != controlPath {
			next.ServeHTTP(w, r)
			return
		}
		c.serveControl(w, r, hooks)
	})
}
