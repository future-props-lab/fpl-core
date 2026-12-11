package apphost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type EmbeddedSourceConfig struct{ CoreRoot, ApplicationRoot, ApplicationID string }
type EmbeddedSourceGrant struct {
	Grant                 protocol.InstallationGrant
	Original, Publication protocol.SourcePublication
	ReceiptSHA256         string
}

func (EmbeddedSourceGrant) Format(w fmt.State, _ rune) {
	fmt.Fprint(w, "[private embedded account handover]")
}
func (EmbeddedSourceGrant) MarshalJSON() ([]byte, error) { return nil, embeddedSwitchError() }

type EmbeddedSourceProvider interface {
	EmbeddedProvider
	ImportPublished(context.Context, EmbeddedConfig, EmbeddedSourceConfig) (EmbeddedSourceGrant, error)
	VerifyPublished(context.Context, EmbeddedConfig) (EmbeddedSourceGrant, error)
}
type embeddedSwitch struct {
	Version                                             int
	State, Application, Instance, Origin, ReceiptSHA256 string
	Old, Next                                           map[string][]byte
	EditorState                                         []byte `json:",omitempty"`
}

const embeddedSwitchFile = ".embedded-source-switch.json"

func embeddedSwitchError() error {
	return fmt.Errorf("原账号单进程交接未核清；保留原数据与切换记录")
}
func switchBytes(v any) []byte { raw, _ := json.Marshal(v); return append(raw, '\n') }
func readEmbeddedSwitch(root string) (*embeddedSwitch, error) {
	raw, e := privatefile.Read(filepath.Join(root, embeddedSwitchFile), 8<<20)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var p embeddedSwitch
	if json.Unmarshal(raw, &p) != nil || p.Version != 1 || (p.State != "prepared" && p.State != "committed") || len(p.Old) != 5 || len(p.Next) != 5 {
		return nil, embeddedSwitchError()
	}
	if len(p.EditorState) > 0 && !completedEmbeddedSave(p.EditorState) {
		return nil, embeddedSwitchError()
	}
	for _, name := range []string{"go-owner.json", "identity.json", "go-installation.json", "desktop-entry.json", sourcePublicationName} {
		if len(p.Old[name]) == 0 || len(p.Next[name]) == 0 {
			return nil, embeddedSwitchError()
		}
	}
	return &p, nil
}

func completedEmbeddedSave(raw []byte) bool {
	var state editorState
	if json.Unmarshal(raw, &state) != nil || state.Schema != 1 || state.LocalStop || state.Sessions == nil || state.Phase != "ready" || state.Operation == "" || len(state.Blocked) != 0 {
		return false
	}
	for id, row := range state.Sessions {
		if id == "" || row.Owner == "" || row.Ack != state.Operation || row.Error != "" {
			return false
		}
	}
	return true
}
func checkEmbeddedSwitch(root string) error {
	p, e := readEmbeddedSwitch(root)
	if e != nil {
		return e
	}
	if p == nil {
		return nil
	}
	if p.State != "committed" {
		return embeddedSwitchError()
	}
	for name, want := range p.Next {
		got, e := privatefile.Read(filepath.Join(root, name), 32<<10)
		if e != nil || !bytes.Equal(got, want) {
			return embeddedSwitchError()
		}
	}
	return nil
}

// MigrateEmbedded changes only host metadata after a complete independent Core
// import. Business stores, current content, app session keys and frozen history
// are left in their original owned directory. Interrupted metadata publication
// is explicit and resumable; normal startup refuses a mixed set of bindings.
func (d Definition) MigrateEmbedded(ctx context.Context, root, sourceCore string, port int) error {
	provider, ok := d.Embedded.(EmbeddedSourceProvider)
	if !ok || port < 1024 || port > 65535 || sourceCore == "" {
		return embeddedSwitchError()
	}
	owner, e := d.owned(root)
	if e != nil {
		return e
	}
	lock, e := lifecycle.Acquire(root)
	if e != nil {
		return e
	}
	defer lock.Close()
	c := EmbeddedConfig{Root: filepath.Join(root, "core"), ApplicationID: d.ApplicationID, Origin: fmt.Sprintf("http://127.0.0.1:%d", port)}
	plan, e := readEmbeddedSwitch(root)
	if e != nil {
		return e
	}
	if plan == nil {
		if owner.Embedded {
			return embeddedSwitchError()
		}
		var editorProof []byte
		if owner.Editors {
			raw, e := privatefile.Read(filepath.Join(root, "hub-lifecycle.json"), 4<<20)
			if e != nil || !completedEmbeddedSave(raw) {
				return fmt.Errorf("请先通过本工坊正常 stop 完成保存与任务核对，再迁入单进程")
			}
			editorProof = raw
		}
		restored, e := provider.ImportPublished(ctx, c, EmbeddedSourceConfig{sourceCore, root, d.ApplicationID})
		if e != nil {
			return e
		}
		plan = &embeddedSwitch{Version: 1, State: "prepared", Application: d.ApplicationID, Instance: owner.Instance, Origin: c.Origin, ReceiptSHA256: restored.ReceiptSHA256, Old: map[string][]byte{}, Next: map[string][]byte{}}
		plan.EditorState = editorProof
		for _, name := range []string{"go-owner.json", "identity.json", "go-installation.json", "desktop-entry.json", sourcePublicationName} {
			raw, e := privatefile.Read(filepath.Join(root, name), 32<<10)
			if e != nil {
				return e
			}
			plan.Old[name] = raw
		}
		var original protocol.SourcePublication
		if json.Unmarshal(plan.Old[sourcePublicationName], &original) != nil || original != restored.Original {
			return embeddedSwitchError()
		}
		plan.Next, e = d.switchMetadata(owner, restored, c)
		if e != nil {
			return e
		}
		if e = privatefile.JSON(filepath.Join(root, embeddedSwitchFile), plan); e != nil {
			return e
		}
	}
	if plan.State == "prepared" && len(plan.EditorState) > 0 {
		current, e := privatefile.Read(filepath.Join(root, "hub-lifecycle.json"), 4<<20)
		if e != nil || !bytes.Equal(current, plan.EditorState) {
			return embeddedSwitchError()
		}
	}
	if plan.Application != d.ApplicationID || plan.Instance != owner.Instance || plan.Origin != c.Origin {
		return embeddedSwitchError()
	}
	restored, e := provider.VerifyPublished(ctx, c)
	if e != nil {
		return e
	}
	if restored.ReceiptSHA256 != plan.ReceiptSHA256 {
		return embeddedSwitchError()
	}
	next, e := d.switchMetadata(owner, restored, c)
	if e != nil {
		return e
	}
	for name, want := range next {
		if !bytes.Equal(plan.Next[name], want) {
			return embeddedSwitchError()
		}
	}
	// The owner marker is published last; a crash at any earlier step remains
	// blocked by the prepared switch journal, rather than falling back to HTTP.
	for _, name := range []string{"identity.json", "go-installation.json", "desktop-entry.json", sourcePublicationName, "go-owner.json"} {
		current, e := privatefile.Read(filepath.Join(root, name), 32<<10)
		if e != nil {
			return e
		}
		if !bytes.Equal(current, plan.Old[name]) && !bytes.Equal(current, plan.Next[name]) {
			return embeddedSwitchError()
		}
		if !bytes.Equal(current, plan.Next[name]) {
			if e = privatefile.Write(filepath.Join(root, name), plan.Next[name]); e != nil {
				return e
			}
		}
	}
	if _, e = provider.VerifyPublished(ctx, c); e != nil {
		return e
	}
	plan.State = "committed"
	if e = privatefile.JSON(filepath.Join(root, embeddedSwitchFile), plan); e != nil {
		return e
	}
	if e = checkEmbeddedSwitch(root); e != nil {
		return e
	}
	h := sha256.Sum256([]byte(restored.Grant.AccountID))
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"state": "embedded", "application_id": d.ApplicationID, "account_sha256": hex.EncodeToString(h[:]), "business_directory_retained": true, "receipt_sha256": restored.ReceiptSHA256})
}
func (d Definition) switchMetadata(owner serviceOwner, r EmbeddedSourceGrant, c EmbeddedConfig) (map[string][]byte, error) {
	g, p := r.Grant, r.Publication
	if g.Version != 1 || g.Client == nil || g.AccountID == "" || g.AccountID != r.Original.AccountID || g.Client.ID != d.ApplicationID || g.Origin != c.Origin || g.ApplicationOrigin != c.Origin || p.AccountID != g.AccountID || p.ApplicationID != d.ApplicationID || p.ApplicationInstance != owner.Instance || p.CoreOrigin != c.Origin || p.ApplicationOrigin != c.Origin || p.ProviderSHA256 != r.Original.ProviderSHA256 {
		return nil, embeddedSwitchError()
	}
	owner.Embedded = true
	identity := IdentityConfig{Origin: g.Origin, ID: g.Client.ID, Token: g.Client.Token}
	installation := installationRecord{Schema: 1, CoreOrigin: g.Origin, InstallationBinding: protocol.InstallationBinding{ApplicationID: d.ApplicationID, AccountID: g.AccountID, ApplicationOrigin: g.ApplicationOrigin, BridgeID: g.Bridge.ID}}
	desktop := desktopEntryRecord{Schema: 1, Instance: owner.Instance, Application: d.ApplicationID, Account: g.AccountID, CoreOrigin: g.Origin, Origin: g.ApplicationOrigin, BridgeToken: g.Bridge.Token}
	return map[string][]byte{"go-owner.json": switchBytes(owner), "identity.json": switchBytes(identity), "go-installation.json": switchBytes(installation), "desktop-entry.json": switchBytes(desktop), sourcePublicationName: switchBytes(p)}, nil
}
