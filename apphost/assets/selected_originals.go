package assets

import (
	"context"
	"database/sql"
	"os"
	"slices"
)

// DescribeSelectedOriginal reads current scope through a registered provider's
// SelectedReferencePolicy. This creates no reference set, intent or pin. The
// requested original must be explicitly selected for fresh metadata, never a
// carried historical file. Public metadata contains no private storage path.
func (s *Store) DescribeSelectedOriginal(ctx context.Context, owner, service string, change ReferenceChange, id string) (Description, error) {
	asset, err := s.selectedOriginal(ctx, owner, service, change, id)
	if err != nil {
		return Description{}, err
	}
	return asset.Description(), nil
}

// ContentSelectedOriginal holds the normal anchored original FD between two
// current-scope snapshots. The complete asset row and FD version must stay
// unchanged. The caller remains responsible for full bytes/SHA validation and
// rechecking its own source project and authorization around expensive IO.
func (s *Store) ContentSelectedOriginal(ctx context.Context, owner, service string, change ReferenceChange, id string) (file *os.File, description Description, resultErr error) {
	before, err := s.selectedOriginal(ctx, owner, service, change, id)
	if err != nil {
		return nil, description, err
	}
	file, opened, err := s.Content(ctx, owner, id)
	if err != nil {
		return nil, description, err
	}
	defer func() {
		if resultErr != nil {
			file.Close()
			file = nil
			description = Description{}
		}
	}()
	if before != opened {
		return file, description, selectedOriginalChanged()
	}
	version, err := file.Stat()
	if err != nil {
		return file, description, err
	}
	after, err := s.selectedOriginal(ctx, owner, service, change, id)
	if err != nil {
		return file, description, err
	}
	latest, err := file.Stat()
	if err != nil {
		return file, description, err
	}
	if after != before || !sameOriginalVersion(version, latest) {
		return file, description, selectedOriginalChanged()
	}
	if err := ctx.Err(); err != nil {
		return file, description, err
	}
	return file, after.Description(), nil
}
func selectedOriginalChanged() error {
	return referenceError("selected_original_changed", "选定原件范围或版本已变化")
}
func (s *Store) selectedOriginal(ctx context.Context, owner, service string, change ReferenceChange, id string) (Asset, error) {
	var out Asset
	if s == nil || !referenceID.MatchString(owner) || !referenceID.MatchString(id) {
		return out, selectedOriginalChanged()
	}
	policy := s.policies[service]
	selected, ok := policy.(SelectedReferencePolicy)
	if policy == nil || !ok {
		return out, referenceError("reference_policy_required", "选定原件需要明确登记的当前读取策略")
	}
	canonical, err := s.canonicalReference(service, change)
	if err != nil {
		return out, err
	}
	if !slices.Contains(policy.ResourceKinds(), canonical.Kind) || canonical.MetadataAssets == nil || !slices.Contains(canonical.Assets, id) || !slices.Contains(*canonical.MetadataAssets, id) || canonical.CarriedAssets != nil && slices.Contains(*canonical.CarriedAssets, id) {
		return out, selectedOriginalChanged()
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = describe(ctx, tx, owner, id)
	if err != nil {
		return Asset{}, err
	}
	// No predecessor/reference-set identity is supplied. A historic pin is never
	// consulted as current permission, even by a provider asking InheritedFile.
	facts := selectedOriginalFacts{query: tx, owner: owner}
	if err := selected.ValidateSelectedAsset(ctx, facts, canonical, out); err != nil {
		return Asset{}, err
	}
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	return out, nil
}

type selectedOriginalFacts struct {
	query rowQuery
	owner string
}

func (f selectedOriginalFacts) LinkedLibraryFile(ctx context.Context, project, id string) (bool, error) {
	return (referenceFacts{query: f.query, owner: f.owner}).LinkedLibraryFile(ctx, project, id)
}
func (selectedOriginalFacts) InheritedFile(context.Context, string) (bool, error) { return false, nil }
