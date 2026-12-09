package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func (d Definition) owned(root string) (serviceOwner, error) {
	owner, err := d.ownedForMaintenance(root)
	if err != nil {
		return owner, err
	}
	if _, err := os.Lstat(filepath.Join(root, ".storage-paused")); err == nil {
		return owner, fmt.Errorf("应用存储仍处于停写状态")
	} else if !os.IsNotExist(err) {
		return owner, err
	}
	return owner, nil
}

func (d Definition) ownedForMaintenance(root string) (serviceOwner, error) {
	var owner serviceOwner
	if _, err := privatefile.CheckRoot(root); err != nil {
		return owner, err
	}
	raw, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	if err != nil {
		return owner, err
	}
	if json.Unmarshal(raw, &owner) != nil || owner.Schema != 1 || owner.Application != d.ApplicationID || owner.Runtime != "go" || owner.Instance == "" {
		return owner, fmt.Errorf("应用存储归属或版本不匹配")
	}
	return owner, nil
}
func (d Definition) control(ctx context.Context, action, root, web string, port int, options ...serviceOptions) error {
	owner, err := d.owned(root)
	if err != nil {
		return err
	}
	id := daemon.Identity{Service: d.ApplicationID, Instance: owner.Instance}
	var state daemon.State
	switch action {
	case "start":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{"serve", "--data-root", root, "--port", fmt.Sprint(port)}
		if web != "" {
			args = append(args, "--web-root", web)
		}
		if len(options) > 0 && options[0].DesktopEntry {
			args = append(args, "--desktop-entry")
		}
		state, err = daemon.Start(ctx, daemon.StartOptions{Root: root, Identity: id, Executable: exe, Args: args})
		if err != nil {
			return err
		}
	case "status":
		state, err = daemon.Status(ctx, root, id)
	case "stop":
		option := daemon.StopOptions{}
		if len(options) > 0 {
			option.Discard = options[0].Discard
		}
		state, err = daemon.Stop(ctx, root, id, option)
	case "resume":
		state, err = daemon.Resume(ctx, root, id)
	default:
		return fmt.Errorf("未知应用控制操作")
	}
	if err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}
