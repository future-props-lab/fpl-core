package catalog

import (
	"context"
	"slices"
)

// VerifySourceMember proves membership only in this reader-attested identity
// snapshot. It grants no target write, account activation or execution right.
func (s SourceSnapshot) VerifySourceMember(ctx context.Context, owner, manifestSHA256, identitySHA256 string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.readerVerified || s.validate() != nil || !legacyDigest(manifestSHA256) || !legacyDigest(identitySHA256) || s.source.ManifestSHA256 != manifestSHA256 || s.source.IdentitySHA256 != identitySHA256 || !slices.Contains(s.accounts, owner) {
		return sourceCatalogApplyError()
	}
	return nil
}
