package assets

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type selectedProjectPolicy struct{}

func (selectedProjectPolicy) ResourceKinds() []string { return []string{"document"} }
func (p selectedProjectPolicy) Canonical(c ReferenceChange) (ReferenceChange, error) {
	if c.MetadataAssets == nil && c.CarriedAssets == nil {
		return CanonicalBasicReference(c, p.ResourceKinds())
	}
	if c.MetadataAssets == nil || c.CarriedAssets == nil {
		return c, fault.New(422, "invalid_reference_kind", "both selections required")
	}
	return CanonicalSelectedReference(c, p.ResourceKinds())
}
func (selectedProjectPolicy) Parse(raw json.RawMessage) (ReferenceChange, error) {
	return ParseSelectedReference(raw)
}
func (selectedProjectPolicy) ValidateAsset(c ReferenceChange, a Asset) error {
	if a.ProjectID.Valid && a.ProjectID.String == c.ResourceID {
		return nil
	}
	return fault.New(422, "scope_mismatch", "needs owned project")
}
func (selectedProjectPolicy) ValidateSelectedAsset(ctx context.Context, facts ReferenceFacts, c ReferenceChange, a Asset) error {
	if a.GalgameProjectID.Valid || a.VideoProjectID.Valid || a.MotionProjectID.Valid {
		return fault.New(422, "scope_mismatch", "other application")
	}
	if a.ProjectID.Valid && a.ProjectID.String == c.ResourceID {
		return nil
	}
	if isLibrary(a) {
		linked, err := facts.LinkedLibraryFile(ctx, c.ResourceID, a.ID)
		if err != nil {
			return err
		}
		if linked {
			return nil
		}
		if c.CarriedAssets != nil && slices.Contains(*c.CarriedAssets, a.ID) {
			inherited, err := facts.InheritedFile(ctx, a.ID)
			if err != nil {
				return err
			}
			if inherited {
				return nil
			}
		}
	}
	return fault.New(422, "scope_mismatch", "file is not linked or inherited")
}
func (selectedProjectPolicy) CarryUnavailable(c ReferenceChange, id string, cause error) bool {
	var problem *fault.Error
	return c.CarriedAssets != nil && slices.Contains(*c.CarriedAssets, id) && errors.As(cause, &problem) && (problem.Status == 404 || problem.Code == "scope_mismatch")
}
func selectedChange(request string, expected int64, ids, metadata, carried []string) ReferenceChange {
	if ids == nil {
		ids = []string{}
	}
	if metadata == nil {
		metadata = []string{}
	}
	if carried == nil {
		carried = []string{}
	}
	return ReferenceChange{RequestID: request, Kind: "document", ResourceID: "project", Expected: expected, Assets: ids, MetadataAssets: &metadata, CarriedAssets: &carried}
}
func TestSelectedReferenceMetadataAndUnavailableMatchActualAllowedPins(t *testing.T) {
	_, db, root := assetFixture(t)
	ctx := context.Background()
	policy := selectedProjectPolicy{}
	s, err := New(ctx, db, root, PolicyDeclaration{Service: "selected-provider", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	link := func(identity, owner, asset string) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO asset_visual_project_links(id,owner_user_id,project_id,asset_id,display_name,revision,created_at,updated_at) VALUES(?,?,'project',?,'Linked',0,'2026-01-01','2026-01-01')`, identity, owner, asset)
		if err != nil {
			t.Fatal(err)
		}
	}
	link("owned-link", "owner", "audio")
	input := selectedChange("new", -1, []string{"audio", "private", "missing", "foreign"}, []string{"audio", "private", "missing", "foreign"}, []string{"missing", "foreign"})
	result, err := s.PrepareLibraryReferences(ctx, "owner", "selected-provider", input)
	if err != nil || result.Metadata == nil || len(*result.Metadata) != 2 || result.UnavailableAssets == nil || !reflect.DeepEqual(*result.UnavailableAssets, []string{"foreign", "missing"}) {
		t.Fatal(result, err)
	}
	if (*result.Metadata)[0].ID != "audio" || (*result.Metadata)[1].ID != "private" {
		t.Fatal("described unavailable/foreign asset", *result.Metadata)
	}
	if count(t, db, `SELECT count(*) FROM asset_prepared_pins WHERE asset_id IN ('missing','foreign')`) != 0 {
		t.Fatal("unavailable references became physical pins")
	}
	if _, err = s.CommitReferences(ctx, "owner", "selected-provider", result.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if count(t, db, `SELECT count(*) FROM asset_reference_pins`) != 2 {
		t.Fatal("committed pins did not match actually available files")
	}
	if _, err = db.Exec(`DELETE FROM asset_visual_project_links WHERE id='owned-link'`); err != nil {
		t.Fatal(err)
	}
	inherited := selectedChange("inherited", 0, []string{"audio"}, []string{"audio"}, []string{"audio"})
	kept, err := s.PrepareLibraryReferences(ctx, "owner", "selected-provider", inherited)
	if err != nil || kept.Metadata == nil || len(*kept.Metadata) != 1 || (*kept.Metadata)[0].ID != "audio" || len(*kept.UnavailableAssets) != 0 {
		t.Fatal("committed inherited pin lost", kept, err)
	}
	if _, err = s.CommitReferences(ctx, "owner", "selected-provider", kept.IntentID, 1, false); err != nil {
		t.Fatal(err)
	}
	link("foreign-link", "different-owner", "audio-next")
	unlinked := selectedChange("not-linked", 1, []string{"audio-next"}, []string{"audio-next"}, []string{})
	if _, err = s.PrepareLibraryReferences(ctx, "owner", "selected-provider", unlinked); err == nil {
		t.Fatal("foreign placement granted project access")
	}
	link("next-link", "owner", "audio-next")
	predecessor, err := s.PrepareLibraryReferences(ctx, "owner", "selected-provider", selectedChange("predecessor", 1, []string{"audio-next"}, []string{"audio-next"}, []string{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DELETE FROM asset_visual_project_links WHERE id='next-link'`); err != nil {
		t.Fatal(err)
	}
	sameRevision, err := s.PrepareLibraryReferences(ctx, "owner", "selected-provider", selectedChange("same-revision", 1, []string{"audio-next"}, []string{"audio-next"}, []string{"audio-next"}))
	if err != nil || sameRevision.UnavailableAssets == nil || !reflect.DeepEqual(*sameRevision.UnavailableAssets, []string{"audio-next"}) {
		t.Fatal("same revision preparation became inheritance", sameRevision, err)
	}
	successor, err := s.PrepareLibraryReferences(ctx, "owner", "selected-provider", selectedChange("successor", 2, []string{"audio-next"}, []string{"audio-next"}, []string{"audio-next"}))
	if err != nil || successor.Metadata == nil || len(*successor.Metadata) != 1 || len(*successor.UnavailableAssets) != 0 {
		t.Fatal("earlier unsettled source pin was lost", predecessor, successor, err)
	}
	// The accepted reply is immutable, even after placement changes and local callers mutate their view.
	(*successor.Metadata)[0].ID = "changed-view"
	replay, err := s.PreparedReference(ctx, "owner", "selected-provider", selectedChange("successor", 2, []string{"audio-next"}, []string{"audio-next"}, []string{"audio-next"}))
	if err != nil || replay == nil || (*replay.Metadata)[0].ID != "audio-next" {
		t.Fatal("receipt metadata aliased caller memory", replay, err)
	}
}
func TestSelectedReferenceShapeCannotExtendBasicOrBorrowOtherFields(t *testing.T) {
	cases := []ReferenceChange{
		selectedChange("duplicate", 0, []string{"audio"}, []string{"audio", "audio"}, []string{}),
		selectedChange("not-subset", 0, []string{"audio"}, []string{"private"}, []string{}),
		selectedChange("bad-carried", 0, []string{"audio"}, []string{"audio"}, []string{"private"}),
	}
	for _, input := range cases {
		if _, err := CanonicalSelectedReference(input, []string{"document"}); err == nil {
			t.Fatal("invalid selected shape", input.RequestID)
		}
	}
	input := selectedChange("selection", 0, []string{"audio"}, []string{"audio"}, []string{})
	if _, err := CanonicalBasicReference(input, []string{"document"}); err == nil {
		t.Fatal("basic policy accepted selected fields")
	}
	if _, err := input.Canonical("galgame"); err == nil {
		t.Fatal("legacy story policy ignored new carried field")
	}
	for _, raw := range []string{`{"request_id":"a","visual_upload":{}}`, `{"request_id":"a","galgame_project_removal":true}`, `null`} {
		if _, err := ParseSelectedReference(json.RawMessage(raw)); err == nil {
			t.Fatal("unknown command admitted", raw)
		}
	}
	_, db, root := assetFixture(t)
	s, err := New(context.Background(), db, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PrepareLibraryReferences(context.Background(), "owner", "not-registered", input); err == nil {
		t.Fatal("unregistered selection policy admitted")
	}
}

func TestReferenceDigestPreservesOldRequestsAndSelectedUnicodeFingerprint(t *testing.T) {
	old := ReferenceChange{RequestID: "legacy", Kind: "project", ResourceID: "project", Expected: 0, Assets: []string{"audio"}}
	digest, err := old.Digest()
	if err != nil || digest != "4a1ed5abd6d91b0c766a5413d77bf91d9cf8b8c85d08684f5855b3390cf612ec" {
		t.Fatal("old receipt identity changed", digest, err)
	}
	// Golden value uses the original Python sorted ASCII compact JSON contract.
	input := selectedChange("selected", 2, []string{"中文", "a"}, []string{"中文", "a"}, []string{"中文"})
	digest, err = input.Digest()
	if err != nil || digest != "3a4651efb705518cf36cf95d0bdf6a63fa9c5a955696ccfa6358369f5684628b" {
		t.Fatal("selected receipt identity changed", digest, err)
	}
}
