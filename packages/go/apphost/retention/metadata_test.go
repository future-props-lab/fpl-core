package retention

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

type metadataPolicy struct{}

func (metadataPolicy) ResourceKinds() []string { return []string{"project"} }
func (p metadataPolicy) Canonical(c assets.ReferenceChange) (assets.ReferenceChange, error) {
	return assets.CanonicalSelectedReference(c, p.ResourceKinds())
}
func (metadataPolicy) Parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	return assets.ParseSelectedReference(raw)
}
func (metadataPolicy) ValidateAsset(assets.ReferenceChange, assets.Asset) error { return nil }

type metadataRefs struct {
	*fixtureReferences
	prepares, lookups int
	lose              bool
}

func (f *metadataRefs) PrepareLibraryReferences(ctx context.Context, owner, service string, c assets.ReferenceChange) (assets.ReferenceReceipt, error) {
	f.prepares++
	r, err := f.fixtureReferences.PrepareLibraryReferences(ctx, owner, service, c)
	if f.lose {
		f.lose = false
		return assets.ReferenceReceipt{}, errors.New("lost accepted receipt")
	}
	return r, err
}
func (f *metadataRefs) PreparedReference(ctx context.Context, owner, service string, c assets.ReferenceChange) (*assets.ReferenceReceipt, error) {
	f.lookups++
	return f.fixtureReferences.PreparedReference(ctx, owner, service, c)
}
func metadataPreparation() (Prepared, assets.ReferenceReceipt) {
	metadata, carried := []string{"a", "missing"}, []string{"missing"}
	change := request("metadata")
	change.Assets = []string{"a", "missing"}
	change.MetadataAssets = &metadata
	change.CarriedAssets = &carried
	descriptions := []assets.Description{{ID: "a", OriginalFilename: "原件.png", Kind: "image", Revision: 2}}
	missing := []string{"missing"}
	return Prepared{Change: change}, assets.ReferenceReceipt{IntentID: "accepted", State: "prepared", Metadata: &descriptions, UnavailableAssets: &missing}
}
func TestPreparedMetadataRequiresExactDescriptorsAndUnavailableSubset(t *testing.T) {
	for _, mode := range []string{"valid", "missing-descriptors", "null-descriptors", "empty-descriptors", "extra-descriptor", "reordered", "missing-unavailable", "null-unavailable", "foreign-unavailable", "duplicate-unavailable", "wrong-intent", "wrong-state"} {
		t.Run(mode, func(t *testing.T) {
			p, r := metadataPreparation()
			switch mode {
			case "missing-descriptors":
				r.Metadata = nil
			case "null-descriptors":
				var missing []assets.Description
				r.Metadata = &missing
			case "empty-descriptors":
				r.Metadata = &[]assets.Description{}
			case "extra-descriptor":
				*r.Metadata = append(*r.Metadata, assets.Description{ID: "missing"})
			case "reordered":
				(*r.Metadata)[0].ID = "other"
			case "missing-unavailable":
				r.UnavailableAssets = nil
			case "null-unavailable":
				var missing []string
				r.UnavailableAssets = &missing
			case "foreign-unavailable":
				r.UnavailableAssets = &[]string{"a"}
			case "duplicate-unavailable":
				r.UnavailableAssets = &[]string{"missing", "missing"}
			case "wrong-intent":
				p.IntentID = "other"
			case "wrong-state":
				r.State = "committed"
			}
			result, err := preparedMetadata(p, r)
			if mode != "valid" {
				if err == nil {
					t.Fatal("incomplete or inconsistent accepted receipt was trusted")
				}
				return
			}
			if err != nil || result.Metadata == nil || (*result.Metadata)[0].OriginalFilename != "原件.png" || !reflect.DeepEqual(result.UnavailableAssets, []string{"missing"}) {
				t.Fatal(result, err)
			}
			(*r.Metadata)[0].ID = "mutated"
			(*r.UnavailableAssets)[0] = "mutated"
			if (*result.Metadata)[0].ID != "a" || result.UnavailableAssets[0] != "missing" {
				t.Fatal("accepted metadata aliases transport buffers")
			}
		})
	}
	p, r := metadataPreparation()
	p.Change.MetadataAssets = &[]string{}
	r.Metadata = &[]assets.Description{}
	if result, err := preparedMetadata(p, r); err != nil || result.Metadata == nil || *result.Metadata == nil {
		t.Fatal("explicit empty descriptor set became missing", result, err)
	}
}
func TestMetadataSourceReplaysAcceptedReceiptAfterLostAcknowledgement(t *testing.T) {
	original, db, fixture := sourceFixture(t)
	_ = original
	refs := &metadataRefs{fixtureReferences: fixture, lose: true}
	source, err := NewWithPolicy(db, refs, "annotation_reference_mutations", "selected", metadataPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	p, r := metadataPreparation()
	fixture.prepared["owner:"+p.Change.RequestID] = r
	ctx := context.Background()
	if _, err = source.Prepare(ctx, "owner", p.Change); err == nil || state(t, db, p.Change.RequestID) != "preparing" {
		t.Fatal("lost acknowledgement published preparation", err)
	}
	accepted, err := source.Prepare(ctx, "owner", p.Change)
	if err != nil || accepted.IntentID != r.IntentID || accepted.Metadata == nil {
		t.Fatal(accepted, err)
	}
	if state(t, db, p.Change.RequestID) != "prepared" {
		t.Fatal("accepted receipt not retained")
	}
	again, err := source.Prepare(ctx, "owner", p.Change)
	if err != nil || again.Metadata == nil || (*again.Metadata)[0].ID != "a" || refs.prepares != 2 || refs.lookups != 1 {
		t.Fatal("replay omitted descriptor lookup", refs.prepares, refs.lookups, again, err)
	}
	delete(fixture.prepared, "owner:"+p.Change.RequestID)
	if _, err = source.Prepare(ctx, "owner", p.Change); err == nil {
		t.Fatal("lost accepted receipt was replaced with empty metadata")
	}
	// A source restart must reacquire exactly the accepted immutable receipt too.
	fixture.prepared["owner:"+p.Change.RequestID] = r
	restarted, err := NewWithPolicy(db, refs, "annotation_reference_mutations", "selected", metadataPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if recovered, err := restarted.Prepare(ctx, "owner", p.Change); err != nil || recovered.Metadata == nil || recovered.UnavailableAssets[0] != "missing" {
		t.Fatal(recovered, err)
	}
}
func TestInvalidMetadataDoesNotPublishPreparedSource(t *testing.T) {
	_, db, fixture := sourceFixture(t)
	source, err := NewWithPolicy(db, fixture, "annotation_reference_mutations", "selected", metadataPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	p, r := metadataPreparation()
	r.Metadata = nil
	fixture.prepared["owner:"+p.Change.RequestID] = r
	if _, err = source.Prepare(context.Background(), "owner", p.Change); err == nil || state(t, db, p.Change.RequestID) != "preparing" {
		t.Fatal("invalid reply published source preparation", err)
	}
}
