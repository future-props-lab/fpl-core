package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type editorUpgrade struct {
	Schema      int    `json:"schema_version"`
	Application string `json:"application_id"`
	Instance    string `json:"instance"`
	Phase       string `json:"phase"`
}

// upgrade is explicit offline maintenance of the shared control files only.
// Missing existing leases or secrets never become new empty state. A durable
// intent permits resuming an interrupted first installation without replacing
// either an established control secret or a completed lifecycle document.
func (d Definition) upgrade(ctx context.Context, root string) error {
	owner, err := d.owned(root)
	if err != nil {
		return err
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = ctx.Err(); err != nil {
		return err
	}
	if owner.Embedded {
		if provider, ok := d.Embedded.(interface {
			Upgrade(context.Context, EmbeddedConfig) error
		}); ok {
			identity, err := readIdentity(filepath.Join(root, "identity.json"), d.ApplicationID)
			if err != nil {
				return err
			}
			if err := provider.Upgrade(ctx, EmbeddedConfig{Root: filepath.Join(root, "core"), ApplicationID: d.ApplicationID, Origin: identity.Origin}); err != nil {
				return err
			}
		}
	}
	if !d.Editors {
		return nil
	}
	controlPath := filepath.Join(root, "hub-control.json")
	statePath := filepath.Join(root, "hub-lifecycle.json")
	intentPath := filepath.Join(root, "go-editor-upgrade.json")
	_, controlErr := os.Lstat(controlPath)
	_, stateErr := os.Lstat(statePath)
	if controlErr != nil && !os.IsNotExist(controlErr) {
		return controlErr
	}
	if stateErr != nil && !os.IsNotExist(stateErr) {
		return stateErr
	}
	intent := editorUpgrade{Schema: 1, Application: d.ApplicationID, Instance: owner.Instance, Phase: "preparing"}
	if controlErr == nil && stateErr == nil {
		if _, err = openEditors(root, nil); err != nil {
			return err
		}
		if owner.Editors {
			return preserveEstablishedEditorOwner(root, owner)
		}
	} else {
		if owner.Editors {
			return fmt.Errorf("原编辑会话或控制凭据缺失，禁止创建空替代")
		}
		raw, err := privatefile.Read(intentPath, 4096)
		if os.IsNotExist(err) {
			if !os.IsNotExist(controlErr) || !os.IsNotExist(stateErr) {
				return fmt.Errorf("编辑控制文件不完整且无升级回执，禁止覆盖")
			}
			if err = privatefile.JSON(intentPath, intent); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			var prior editorUpgrade
			if json.Unmarshal(raw, &prior) != nil || prior != intent {
				return fmt.Errorf("编辑屏障升级回执归属或阶段不匹配")
			}
		}
		if stateErr == nil && controlErr != nil {
			return fmt.Errorf("已有编辑会话的原控制凭据缺失")
		}
		if os.IsNotExist(controlErr) {
			if err = initializeEditors(root); err != nil {
				return err
			}
		} else {
			if controlErr != nil {
				return controlErr
			}
			raw, err := privatefile.Read(controlPath, 4096)
			if err != nil {
				return err
			}
			var control struct {
				Token string `json:"token"`
			}
			if json.Unmarshal(raw, &control) != nil || len(control.Token) < 32 {
				return fmt.Errorf("原编辑控制凭据无效")
			}
			if !os.IsNotExist(stateErr) {
				return stateErr
			}
			if err = privatefile.JSON(statePath, editorState{Schema: 1, Phase: "idle", Sessions: map[string]editorLease{}, Blocked: []protocol.LifecycleBlocker{}}); err != nil {
				return err
			}
		}
		if _, err = openEditors(root, nil); err != nil {
			return err
		}
	}
	intent.Phase = "complete"
	if err = privatefile.JSON(intentPath, intent); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["editor_barrier"] = json.RawMessage("true")
	return privatefile.JSON(filepath.Join(root, "go-owner.json"), fields)
}
