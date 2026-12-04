package identity

import (
	"strings"
	"testing"
)

func TestPasswordPolicyPreservesSourceCharacterBoundsAndCommonPasswordChecks(t *testing.T) {
	for _, value := range []string{"short", strings.Repeat("x", 129), "PASSWORDPASSWORD", "paßwordpaßword", "paſſwordpaſſword", "1234567890", string([]byte{0xff}) + strings.Repeat("x", 12)} {
		if _, err := HashPassword(value); err == nil {
			t.Fatal("invalid synthetic password accepted")
		}
	}
	for _, value := range []string{"abcdefghij", strings.Repeat("🧭", 128)} {
		hash, err := HashPassword(value)
		if err != nil || !VerifyPassword(value, hash) {
			t.Fatal("valid source-length password rejected", err)
		}
		if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
			t.Fatal("provider password parameters drifted")
		}
	}
}
