package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

// bootstrapLink is an explicit local CLI disclosure of the original one-use
// proof. It creates neither a user nor a session and cannot reset a used root.
func bootstrapLink(ctx context.Context, root string) error {
	stored, err := ownedRoot(root)
	if err != nil {
		return err
	}
	accounts, err := identity.Open(ctx, filepath.Join(stored.Path, "identity"))
	if err != nil {
		return err
	}
	defer accounts.Close()
	proof, pending, err := accounts.FirstAdminProof(ctx, filepath.Join(stored.Path, "identity"))
	if err != nil {
		return err
	}
	out := map[string]any{"needs_setup": pending}
	if pending {
		state, err := daemon.Status(ctx, stored.Path, daemon.Identity{Service: "fpl-core", Instance: stored.Record.Instance})
		if err != nil {
			return err
		}
		if !state.Running || !state.Ready {
			return fmt.Errorf("请先启动同一Core实例，再打开首账号引导")
		}
		out["url"] = state.Origin + "/setup/first-admin#bootstrap_token=" + url.QueryEscape(proof)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}
