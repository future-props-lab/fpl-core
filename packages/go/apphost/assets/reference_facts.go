package assets

import "context"

type referenceFacts struct {
	query      rowQuery
	owner, set string
	expected   int64
}

func (f referenceFacts) LinkedLibraryFile(ctx context.Context, project, id string) (bool, error) {
	var exists bool
	// This is the original Assets file-placement ledger, not a Canvas document.
	err := f.query.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM asset_visual_project_links WHERE owner_user_id=? AND project_id=? AND asset_id=?)`, f.owner, project, id).Scan(&exists)
	return exists, err
}
func (f referenceFacts) InheritedFile(ctx context.Context, id string) (bool, error) {
	var exists bool
	// A source may have committed before its accepted predecessor pin settled.
	// Only earlier preparations of this exact owned reference set qualify.
	err := f.query.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM asset_reference_pins WHERE owner_user_id=? AND reference_set_id=? AND asset_id=?) OR EXISTS(SELECT 1 FROM asset_prepared_pins p JOIN asset_reference_intents i ON i.id=p.intent_id WHERE p.owner_user_id=? AND i.owner_user_id=? AND i.reference_set_id=? AND i.state='prepared' AND i.expected_resource_revision<? AND p.asset_id=?)`, f.owner, f.set, id, f.owner, f.owner, f.set, f.expected, id).Scan(&exists)
	return exists, err
}
