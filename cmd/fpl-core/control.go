package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

func controlService(ctx context.Context, action, root string, port int, options ...serveOptions) error {
	stored, err := ownedRoot(root)
	if err != nil {
		return err
	}
	id := daemon.Identity{Service: "fpl-core", Instance: stored.Record.Instance}
	var state daemon.State
	switch action {
	case "start":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{"serve", "--data-root", stored.Path, "--port", fmt.Sprint(port)}
		if len(options) > 0 {
			if options[0].WebRoot != "" {
				args = append(args, "--web-root", options[0].WebRoot)
			}
			if options[0].SourceVisual {
				args = append(args, "--source-visual")
			}
			if options[0].DevelopmentLocalSession {
				args = append(args, "--development-local-session")
			}
		}
		state, err = daemon.Start(ctx, daemon.StartOptions{Root: stored.Path, Identity: id, Executable: exe, Args: args})
		if err != nil {
			return err
		}
	case "status":
		state, err = daemon.Status(ctx, stored.Path, id)
	case "stop":
		state, err = daemon.Stop(ctx, stored.Path, id)
	case "resume":
		state, err = daemon.Resume(ctx, stored.Path, id)
	default:
		return fmt.Errorf("未知 Core 服务控制操作")
	}
	if err != nil {
		return err
	}
	out, err := json.Marshal(state)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
