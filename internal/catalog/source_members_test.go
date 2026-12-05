package catalog

import (
	"context"
	"strings"
	"testing"
)

func TestSourceMembersRequireLiveReaderAttestationAndBothHashes(t *testing.T) {
	r, _ := legacyReaderFixture(t)
	s, err := ReadLegacySnapshot(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{legacyOwner, legacyOther} {
		if err = s.VerifySourceMember(context.Background(), owner, s.source.ManifestSHA256, s.source.IdentitySHA256); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"zero", "decoded", "owner", "manifest", "identity", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			v := s
			owner, mf, id := legacyOwner, s.source.ManifestSHA256, s.source.IdentitySHA256
			ctx := context.Background()
			switch mode {
			case "zero":
				v = SourceSnapshot{}
			case "decoded":
				v.readerVerified = false
			case "owner":
				owner = "not-a-member"
			case "manifest":
				mf = strings.Repeat("a", 64)
			case "identity":
				id = strings.Repeat("b", 64)
			case "cancelled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			if err := v.VerifySourceMember(ctx, owner, mf, id); err == nil {
				t.Fatal("unverified membership accepted")
			}
		})
	}
}
