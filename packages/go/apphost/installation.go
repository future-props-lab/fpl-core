package apphost

import (
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"path/filepath"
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
