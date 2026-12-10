package tenants

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

const sourceImportGateName = "source-import.json"

type sourceImportGate struct {
	Schema    int    `json:"schema_version"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	SourceSHA string `json:"identity_source_sha256"`
}

func sourceImportSHA(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}
func sourceImportPending() error {
	return fault.New(409, "source_import_pending", "账号完整迁入尚未完成；身份回执不能解除业务存储屏障")
}
func sourceImportInvalid() error {
	return fault.New(409, "source_import_invalid", "账号迁入屏障或准备记录不可核对；须显式检查迁入状态")
}

// CheckSourceImportGate is read-only and never acquires a lifecycle lock. Call
// it after the caller owns that lock, before opening runtimes or listening.
// No completion/release state is accepted by this minimum safety barrier.
func CheckSourceImportGate(root string) error {
	d, err := privatefile.OpenDirectory(root, "provisioning", false)
	if err != nil {
		return sourceImportInvalid()
	}
	defer d.Close()
	f, err := d.Open(sourceImportGateName, 4096)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return sourceImportInvalid()
	}
	defer f.Close()
	var gate sourceImportGate
	if sourceImportRead(f, &gate) != nil || !validSourceImportGate(gate) {
		return sourceImportInvalid()
	}
	return sourceImportPending()
}
func validSourceImportGate(g sourceImportGate) bool {
	return g.Schema == 1 && g.Kind == "source-import" && g.State == "preparing" && sourceImportSHA(g.SourceSHA)
}

// BeginSourceImport is offline preparation under the caller's lifecycle lock.
// It owns only Manager.mu plus the private directory's atomic replacement lock;
// it must not acquire the already-held provider lifecycle lock a second time.
// Same-source retry is permitted. There is intentionally no release method.
func (m *Manager) BeginSourceImport(ctx context.Context, sourceSHA string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.beginSourceImportLocked(ctx, sourceSHA)
}
func (m *Manager) beginSourceImportLocked(ctx context.Context, sourceSHA string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.closed || m.stopping || len(m.opened) != 0 || !sourceImportSHA(sourceSHA) {
		return sourceImportInvalid()
	}
	d, err := privatefile.OpenDirectory(m.root, "provisioning", false)
	if err != nil {
		return sourceImportInvalid()
	}
	defer d.Close()
	expected := sourceImportGate{1, "source-import", "preparing", sourceSHA}
	matches := func(f *os.File) error {
		if f == nil {
			return nil
		}
		var actual sourceImportGate
		if sourceImportRead(f, &actual) != nil || !validSourceImportGate(actual) || actual != expected {
			return sourceImportInvalid()
		}
		return nil
	}
	// Fast read-only retry path; Replace's checked commit remains authoritative
	// if another offline preparer publishes between this read and our write.
	f, err := d.Open(sourceImportGateName, 4096)
	if err == nil {
		defer f.Close()
		return matches(f)
	}
	if !os.IsNotExist(err) {
		return sourceImportInvalid()
	}
	raw, err := json.Marshal(expected)
	if err != nil {
		return sourceImportInvalid()
	}
	_, err = d.Replace(ctx, sourceImportGateName, bytes.NewReader(raw), 4096, matches)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return sourceImportInvalid()
	}
	return nil
}
func (m *Manager) checkSourceImportLocked(a protocol.Account) error {
	if m.sourceVisual != nil {
		return m.sourceVisual.AdmitAccount(context.Background(), a.ID)
	}
	if err := CheckSourceImportGate(m.root); err != nil {
		return err
	}
	if a.Legacy {
		return nil
	}
	d, err := privatefile.OpenDirectory(m.root, "provisioning", false)
	if err != nil {
		return sourceImportInvalid()
	}
	defer d.Close()
	f, err := d.Open(key(a.ID)+".json", 4096)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return sourceImportInvalid()
	}
	defer f.Close()
	var record intent
	if sourceImportRead(f, &record) != nil || record.Schema != 1 || record.AccountID != a.ID || (record.Status != "prepared" && record.Status != "ready") {
		return sourceImportInvalid()
	}
	switch record.MigrationSource {
	case "", "first-admin":
		return nil
	}
	// Older builds may already have written ready for an imported profile. A
	// retained source digest is still migration evidence, not proof of completion.
	if sourceImportSHA(record.MigrationSource) {
		return sourceImportPending()
	}
	return sourceImportInvalid()
}
func sourceImportRead(f *os.File, out any) error {
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 4096 {
		return sourceImportInvalid()
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(raw) > 4096 {
		return sourceImportInvalid()
	}
	// Both gate/intent records are flat objects. Reject duplicate keys before
	// typed decoding; a later decoder must not interpret a different last value.
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return sourceImportInvalid()
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return sourceImportInvalid()
		}
		seen[name] = true
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return sourceImportInvalid()
		}
	}
	if _, err = d.Token(); err != nil {
		return sourceImportInvalid()
	}
	if _, err = d.Token(); err != io.EOF {
		return sourceImportInvalid()
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return sourceImportInvalid()
	}
	return nil
}
