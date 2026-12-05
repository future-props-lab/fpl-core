package codeagents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Upgrade is called under the provider's offline service lock. Established
// missing settings never become disabled defaults. A first-install intent is
// bound to the stable Core instance and permits only its own interrupted work.
func Upgrade(root, instance string, registered bool) error {
	dir := filepath.Join(root, "agent-runtime")
	if registered {
		_, err := Open(root, instance, nil)
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "config.json")); err == nil {
		_, err := Open(root, instance, nil)
		return err
	} else if !os.IsNotExist(err) {
		return err
	}
	intentPath := filepath.Join(root, "go-agent-runtime-upgrade.json")
	expected := struct {
		Schema   int    `json:"schema_version"`
		Instance string `json:"instance"`
	}{1, instance}
	raw, err := privatefile.Read(intentPath, 4096)
	if os.IsNotExist(err) {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			return fmt.Errorf("CLI 运行目录已存在且无首次升级回执，禁止替代设置")
		}
		if err := privatefile.JSON(intentPath, expected); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		var prior struct {
			Schema   int    `json:"schema_version"`
			Instance string `json:"instance"`
		}
		if json.Unmarshal(raw, &prior) != nil || prior != expected {
			return fmt.Errorf("CLI 运行升级回执不属于此 Core 实例")
		}
	}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return Initialize(root, instance)
	} else if err != nil {
		return err
	}
	if _, err := privatefile.CheckRoot(dir); err != nil {
		return err
	}
	profiles := filepath.Join(dir, "profiles")
	if _, err := os.Lstat(profiles); os.IsNotExist(err) {
		if err = os.Mkdir(profiles, 0700); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := privatefile.CheckRoot(profiles); err != nil {
		return err
	}
	return privatefile.JSON(filepath.Join(dir, "config.json"), defaultConfig(instance))
}
