package assets

import "context"

// CommittedReferenceFacts is an optional retention-only fact port. It reports
// pins in one explicit predecessor set belonging to the same owner and service
// as the current target set. Provider policy must prove the business relation;
// this fact alone grants neither metadata nor original access. Fresh selected
// original readers deliberately do not implement this interface.
type CommittedReferenceFacts interface {
	InheritedFrom(context.Context, string, string, string) (bool, error)
}

func (f referenceFacts) InheritedFrom(ctx context.Context, kind, resource, id string) (bool, error) {
	if !referenceID.MatchString(kind) || !referenceID.MatchString(resource) || !referenceID.MatchString(id) {
		return false, referenceError("invalid_reference_predecessor", "前序保留集合标识无效")
	}
	var exists bool
	err := f.query.QueryRowContext(ctx, `SELECT EXISTS(
	 SELECT 1 FROM asset_reference_sets target
	 JOIN asset_reference_sets predecessor ON predecessor.owner_user_id=target.owner_user_id AND predecessor.service_id=target.service_id
	 JOIN asset_reference_pins pin ON pin.reference_set_id=predecessor.id AND pin.owner_user_id=predecessor.owner_user_id
	 WHERE target.id=? AND target.owner_user_id=? AND predecessor.resource_kind=? AND predecessor.resource_id=?
	 AND predecessor.resource_revision>=0 AND predecessor.deleted=0 AND pin.asset_id=?)`, f.set, f.owner, kind, resource, id).Scan(&exists)
	return exists, err
}

var _ CommittedReferenceFacts = referenceFacts{}
