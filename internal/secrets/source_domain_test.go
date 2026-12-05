package secrets

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/fernet/fernet-go"
)

func TestSourceImportDomainIsStableDistinctAndNotCiphertext(t *testing.T) {
	a, _ := DecodeKey(base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{11}, 32)))
	same, _ := DecodeKey(base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{11}, 32)))
	other, _ := DecodeKey(base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{12}, 32)))
	x, err := a.SourceImportDomain()
	if err != nil || len(x) != 64 {
		t.Fatal("missing opaque domain")
	}
	y, _ := same.SourceImportDomain()
	z, _ := other.SourceImportDomain()
	if x != y || x == z {
		t.Fatal("domain unstable or not key-bound")
	}
	one, _ := a.Encrypt("synthetic")
	two, _ := a.Encrypt("synthetic")
	if one == two {
		t.Fatal("fixture not exercising randomized ciphertext")
	}
	again, _ := a.SourceImportDomain()
	if again != x {
		t.Fatal("ciphertext randomness affected domain")
	}
	for _, bad := range []*Cipher{nil, {}, {key: new(fernet.Key)}} {
		if v, err := bad.SourceImportDomain(); err == nil || v != "" {
			t.Fatal("invalid cipher gained import domain")
		}
	}
}
