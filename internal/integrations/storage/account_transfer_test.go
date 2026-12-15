package storage

import (
	"context"
	"testing"
)

func TestAccountTransferDropsSecretAndRequiresReauthorization(t *testing.T) {
	_, snapshot, _, _ := workspaceSource(t)
	defer snapshot.Close()
	target := workspaceTarget(t)
	if err := target.CopyOrdinaryAccountDefinitions(context.Background(), snapshot); err != nil {
		t.Fatal(err)
	}
	var owner, secret, status string
	var enabled bool
	if err := target.db.QueryRow("SELECT owner_user_id,secret_ciphertext,enabled,status FROM integration_tool_apis WHERE id='tool'").Scan(&owner, &secret, &enabled, &status); err != nil {
		t.Fatal(err)
	}
	if owner != "local-owner" || secret != "" || enabled || status != "unchecked" {
		t.Fatal("secret or authorization crossed accounts")
	}
	var n int
	if err := target.db.QueryRow("SELECT count(*) FROM integration_skill_versions").Scan(&n); err != nil || n == 0 {
		t.Fatal("skill versions lost", err)
	}
}
