package identity

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestProviderInvitationStatusAndViewOracles(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-invitations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Now   string `json:"now"`
		Cases []struct {
			Input struct {
				Invitation
				Deleted *string `json:"deleted_at"`
			} `json:"input"`
			Expected Invitation `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 96 {
		t.Fatal("incomplete source invitation oracle")
	}
	now, err := identityTime(fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := testStore(t)
	for _, sample := range fixture.Cases {
		input := sample.Input
		if _, err := s.db.Exec("INSERT INTO registration_invite_codes(id,name,code_hash,code_hint,secret_ciphertext,enabled,max_uses,used_count,validity_days,expires_at,deleted_at,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)", input.ID, input.Name, digest(input.ID), input.Hint, "synthetic-unused-cipher", input.Enabled, input.MaxUses, input.Used, input.Days, input.Expires, input.Deleted, input.Revision, input.Created, input.Created); err != nil {
			t.Fatal(err)
		}
		record, err := scanInvitation(s.db.QueryRow("SELECT "+invitationColumns+" FROM registration_invite_codes WHERE id=?", input.ID), now)
		if err != nil {
			t.Fatal(err)
		}
		expected := sample.Expected
		for _, stamp := range []*string{&expected.Created, &expected.Expires} {
			value, err := identityTime(*stamp)
			if err != nil {
				t.Fatal(err)
			}
			*stamp = identityStamp(value)
		}
		if !reflect.DeepEqual(record.Invitation, expected) {
			t.Fatalf("source invitation oracle %s: got %#v want %#v", input.ID, record.Invitation, expected)
		}
	}
}
