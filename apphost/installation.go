package apphost

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/client"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type installationRecord struct {
	Schema     int    `json:"schema_version"`
	CoreOrigin string `json:"core_origin"`
	protocol.InstallationBinding
}

func readInstallation(root string) (installationRecord, error) {
	var out installationRecord
	raw, err := privatefile.Read(filepath.Join(root, "go-installation.json"), 8192)
	if err != nil {
		return out, fmt.Errorf("原安装账号绑定不可用；没有创建替代绑定")
	}
	err = json.Unmarshal(raw, &out)
	if err != nil || out.Schema != 1 || out.ApplicationID == "" || out.AccountID == "" || out.BridgeID == "" {
		return out, fmt.Errorf("安装账号绑定无效")
	}
	return out, nil
}

// connectCore is explicit provisioning, separate from start/status. A proof is
// checked by Core before any directory is created. Existing unbound data roots
// require an explicit migration; authorizing a new account cannot adopt them.
func (d Definition) connectCore(ctx context.Context, root, path string) error {
	var grant protocol.InstallationGrant
	raw, err := privatefile.Read(path, 16384)
	if err != nil {
		return fmt.Errorf("安装授权文件不可用")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&grant); err != nil {
		return fmt.Errorf("安装授权格式无效")
	}
	var tail any
	if decoder.Decode(&tail) != io.EOF || grant.Version != 1 || grant.AccountID == "" || len(grant.AccountID) > 100 || grant.ApplicationOrigin == "" || grant.Bridge.Token == "" {
		return fmt.Errorf("安装授权内容不完整")
	}
	var config IdentityConfig
	var prior *installationRecord
	if _, err = os.Lstat(root); err == nil {
		if _, err = privatefile.CheckRoot(root); err != nil {
			return err
		}
		var owner serviceOwner
		data, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
		if err != nil || json.Unmarshal(data, &owner) != nil || owner.Application != d.ApplicationID || owner.Runtime != "go" || !owner.Bound {
			return fmt.Errorf("已有目录缺少已核实安装绑定，须显式迁移，不能自动收养私人数据")
		}
		v, err := readInstallation(root)
		if err != nil {
			return err
		}
		prior = &v
		if v.ApplicationID != d.ApplicationID || v.AccountID != grant.AccountID || v.CoreOrigin != grant.Origin || v.ApplicationOrigin != grant.ApplicationOrigin {
			return fmt.Errorf("已有安装属于其他账号或地址，不会改绑或转移私人数据")
		}
		config, err = readIdentity(filepath.Join(root, "identity.json"), d.ApplicationID)
		if err != nil {
			return err
		}
		if config.Origin != grant.Origin {
			return fmt.Errorf("已有Core身份与安装回执不一致")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if grant.Client != nil {
		if grant.Client.ID != d.ApplicationID || grant.Client.Origin != grant.ApplicationOrigin {
			return fmt.Errorf("安装授权不属于本应用")
		}
		if prior != nil && subtle.ConstantTimeCompare([]byte(config.Token), []byte(grant.Client.Token)) != 1 {
			return fmt.Errorf("原应用凭据已改变，请显式修复配对")
		}
		config = IdentityConfig{Origin: grant.Origin, ID: grant.Client.ID, Token: grant.Client.Token}
	} else if prior == nil {
		return fmt.Errorf("历史配对仅保存凭据摘要，需要原提供方私有身份或显式恢复，不能生成替代凭据")
	}
	sdk, err := client.New(config.Origin, config.ID, config.Token)
	if err != nil {
		return err
	}
	defer sdk.CloseIdleConnections()
	binding, err := sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, grant.Bridge.Token)
	if err != nil {
		return err
	}
	if binding.ApplicationID != d.ApplicationID || binding.AccountID != grant.AccountID || binding.ApplicationOrigin != grant.ApplicationOrigin || binding.BridgeID != grant.Bridge.ID {
		return fmt.Errorf("Core返回的安装绑定与授权不一致")
	}
	if prior == nil {
		record := installationRecord{Schema: 1, CoreOrigin: config.Origin, InstallationBinding: binding}
		if err = d.initializeConfig(ctx, root, config, &record, func(ctx context.Context) error {
			current, err := sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, grant.Bridge.Token)
			if err != nil {
				return err
			}
			if current != binding {
				return fmt.Errorf("安装准备期间账号绑定已改变")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	// No service token, bridge credential or control secret is printed.
	data, _ := json.Marshal(map[string]any{"status": "ready", "application": d.ApplicationID, "account_id": binding.AccountID, "origin": binding.ApplicationOrigin})
	fmt.Println(string(data))
	return nil
}
