package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/cases"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var commonPasswords = map[string]bool{
	"1234567890": true, "adminadminadmin": true, "administrator": true,
	"changemechangeme": true, "passwordpassword": true, "password123456": true,
	"qwertyuiop": true, "welcome123456789": true, "futurepropslab": true,
}

type passwordPolicyError string

func (e passwordPolicyError) Error() string { return string(e) }
func passwordError(err error) error {
	if policy, ok := err.(passwordPolicyError); ok {
		return fault.New(422, "validation", string(policy))
	}
	return err
}

func HashPassword(password string) (string, error) {
	if n := utf8.RuneCountInString(password); !utf8.ValidString(password) || n < 10 || n > 128 {
		return "", passwordPolicyError("密码长度必须为 10–128 位")
	}
	if commonPasswords[cases.Fold().String(password)] {
		return "", passwordPolicyError("请不要使用常见密码")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword accepts the two legacy formats without rewriting the source hash.
func VerifyPassword(password, encoded string) bool {
	if len(password) > 1024 || len(encoded) > 1024 {
		return false
	}
	if strings.HasPrefix(encoded, "$argon2id$") {
		parts := strings.Split(encoded, "$")
		if len(parts) != 6 || parts[2] != "v=19" {
			return false
		}
		var memory, iterations, parallel uint32
		if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallel); err != nil || n != 3 {
			return false
		}
		if memory < 8192 || memory > 65536 || iterations < 1 || iterations > 10 || parallel < 1 || parallel > 4 {
			return false
		}
		salt, err := base64.RawStdEncoding.DecodeString(parts[4])
		if err != nil || len(salt) < 8 || len(salt) > 64 {
			return false
		}
		want, err := base64.RawStdEncoding.DecodeString(parts[5])
		if err != nil || len(want) < 16 || len(want) > 64 {
			return false
		}
		got := argon2.IDKey([]byte(password), salt, iterations, memory, uint8(parallel), uint32(len(want)))
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	parts := strings.Split(encoded, ":")
	if len(parts) == 2 {
		salt, err := hex.DecodeString(parts[0])
		if err != nil || len(salt) != 16 {
			return false
		}
		want, err := hex.DecodeString(parts[1])
		if err != nil || len(want) != 64 {
			return false
		}
		got, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 64)
		return err == nil && subtle.ConstantTimeCompare(got, want) == 1
	}
	// Spend comparable work for missing users without leaking their existence.
	_, _ = scrypt.Key([]byte("invalid-password"), []byte("core-invalid"), 16384, 8, 1, 64)
	return false
}
