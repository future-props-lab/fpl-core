package storage

import "context"

func (r SourceAccountReader) sourceBinding(ctx context.Context, q SourceReadRequest) (SourceImportBinding, error) {
	if r.Members == nil || r.Credentials == nil || r.TargetCipher == nil || r.CheckStaging == nil || !validSkillSegment(q.SourceOwner) || q.TargetAccount == "" || len(q.TargetAccount) > 160 || !sourceImportSHA(q.IdentitySHA256) {
		return SourceImportBinding{}, ErrSourceIntegrations
	}
	f := r.Credentials.Fingerprint()
	domain, err := r.TargetCipher.SourceImportDomain()
	if err != nil || f.SourceRevision != SourceIntegrationsRevision || f.ManifestSHA256 != q.Business.Manifest.SHA256 || !sourceImportSHA(f.ConfigSHA256) {
		return SourceImportBinding{}, ErrSourceIntegrations
	}
	b := SourceImportBinding{q.SourceOwner, q.TargetAccount, SourceIntegrationsRevision, q.Business.Manifest.SHA256, q.Business.Database.SHA256, q.IdentitySHA256, f.ConfigSHA256, domain}
	return b, r.checkSourceBinding(ctx, b)
}
func (r SourceAccountReader) checkSourceBinding(ctx context.Context, b SourceImportBinding) error {
	if r.Members == nil || r.CheckStaging == nil {
		return ErrSourceIntegrations
	}
	if err := r.Members.VerifySourceMember(ctx, b.SourceOwner, b.ManifestSHA256, b.IdentitySHA256); err != nil {
		return err
	}
	return r.CheckStaging(ctx, b)
}
