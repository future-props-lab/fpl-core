package migrationassets

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestOriginalMaintenanceValidatesActualBytesAndLendsOnlyScopedEvidence(t *testing.T) {
	source, dst, _ := metadataFixture(t)
	fingerprint := source.plan.Summary().Source
	config := Config{CustodyRoot: dst.custodyRoot, Source: Source{fingerprint.Revision, fingerprint.ManifestSHA256, fingerprint.IdentitySHA256, fingerprint.AssetsSHA256}, MaximumBytes: 1 << 30}
	if err := dst.custody.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(background, config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var retained Evidence
	var proof Provenance
	err = store.WithOriginal(background, ownerA, assetA, func(e Evidence) error {
		if err := e.Check(background); err != nil {
			return err
		}
		retained = e
		proof = e.Provenance()
		if e.Asset().ID != assetA || e.Asset().OwnerID != ownerA || proof.ContentSHA256 != source.sha || proof.ByteSize != source.size || proof.MIME != "text/plain" || proof.Kind != "document" || len(e.SourceRow()) == 0 {
			t.Fatal("complete original evidence lost")
		}
		row := e.SourceRow()
		row[0] ^= 1
		if e.Check(background) != nil {
			t.Fatal("borrower corrupted original evidence")
		}
		if _, err := json.Marshal(e); !errors.Is(err, ErrUnverified) {
			t.Fatal("evidence serialized as authority")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(retained.Check(background), ErrUnverified) {
		t.Fatal("callback evidence escaped lifetime")
	}
	if queryCount(t, dst.custodyRoot, "custody_original_validations") != 1 || queryCount(t, dst.custodyRoot, "custody_provider_projections") != 0 {
		t.Fatal("format validation activated provider")
	}
	receipt := strings.Repeat("d", 64)
	checks := 0
	verify := func(ctx context.Context, p Projection) error {
		checks++
		if p.Owner != ownerA || p.Application != "dsh-visual-workshop" || p.AssetID != assetA || p.ProviderReceiptSHA256 != receipt || p.SourceFingerprint != proof.SourceFingerprint || p.PlanSHA256 != proof.PlanSHA256 || p.ContentSHA256 != source.sha {
			t.Fatal("projection binding")
		}
		return nil
	}
	denied := errors.New("provider receipt not committed")
	if err = store.Project(background, ownerA, "dsh-visual-workshop", assetA, receipt, func(context.Context, Projection) error { return denied }); !errors.Is(err, denied) {
		t.Fatal("missing provider receipt bypassed", err)
	}
	if queryCount(t, dst.custodyRoot, "custody_provider_projections") != 0 {
		t.Fatal("failed verifier projected")
	}
	if err = store.Project(background, ownerA, "dsh-visual-workshop", assetA, receipt, verify); err != nil {
		t.Fatal(err)
	}
	if checks < 2 || queryCount(t, dst.custodyRoot, "custody_provider_projections") != 1 {
		t.Fatal("independent receipt checks")
	}

	publication := Projection{Owner: ownerA, Application: "dsh-visual-workshop", AssetID: assetA, ProviderReceiptSHA256: receipt, PlanSHA256: proof.PlanSHA256, ManifestSHA256: proof.ManifestSHA256, SourceAssetRowSHA256: proof.SourceAssetRowSHA256, SourceFingerprint: proof.SourceFingerprint, ContentSHA256: proof.ContentSHA256, ByteSize: proof.ByteSize}
	if err = store.VerifyProjection(background, publication); err != nil {
		t.Fatal("actual projection acknowledgement", err)
	}
	publication.ProviderReceiptSHA256 = strings.Repeat("f", 64)
	if store.VerifyProjection(background, publication) == nil {
		t.Fatal("different provider receipt accepted")
	}
	if queryCount(t, dst.custodyRoot, "custody_provider_projections") != 1 {
		t.Fatal("readonly verification created projection")
	}
	config.Source.IdentitySHA256 = strings.Repeat("e", 64)
	store.config = config
	if err = store.WithOriginal(background, ownerA, assetA, func(Evidence) error { t.Fatal("wrong frozen source lent evidence"); return nil }); err == nil {
		t.Fatal("wrong source accepted")
	}
}

func TestOriginalMaintenanceNeverReopensFrozenOriginals(t *testing.T) {
	source, dst, reader := metadataFixture(t)
	s := source.plan.Summary().Source
	store := &Store{store: dst.custody, reader: reader, config: Config{Source: Source{s.Revision, s.ManifestSHA256, s.IdentitySHA256, s.AssetsSHA256}, MaximumBytes: 1 << 30}}
	for _, file := range source.originals {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.WithOriginal(background, ownerA, assetA, func(Evidence) error { return nil }); err != nil {
		t.Fatal("depended on frozen originals", err)
	}
}

func TestOriginalInventoryProvesSourceAbsenceOnlyAfterCompleteCustodyMatch(t *testing.T) {
	source, dst, reader := metadataFixture(t)
	p := source.plan.Summary().Source
	store := &Store{store: dst.custody, reader: reader, config: Config{Source: Source{p.Revision, p.ManifestSHA256, p.IdentitySHA256, p.AssetsSHA256}, MaximumBytes: 1 << 30}}
	var retained Inventory
	err := store.WithInventory(background, source.request, ownerA, func(i Inventory) error {
		retained = i
		if i.OwnerID() != ownerA || i.Check(background) != nil {
			t.Fatal("source owner inventory")
		}
		if i.AssertAbsent(background, assetA) == nil {
			t.Fatal("existing original classified as absent")
		}
		if i.AssertAbsent(background, "66666666-6666-4666-8666-666666666666") != nil {
			t.Fatal("verified absent old reference rejected")
		}
		if i.AssertAbsent(background, "arbitrary-path") == nil {
			t.Fatal("invalid reference classified")
		}
		if _, err := json.Marshal(i); !errors.Is(err, ErrUnverified) {
			t.Fatal("source inventory serialized as authority")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if retained.Check(background) == nil {
		t.Fatal("inventory lease escaped callback")
	}
	// A new/partial custody is not proof that frozen source assets were deleted.
	partial := targets(t)
	partialReader, err := NewMetadataReader(partial.custody)
	if err != nil {
		t.Fatal(err)
	}
	incomplete := &Store{store: partial.custody, reader: partialReader, config: store.config}
	if err = incomplete.WithInventory(background, source.request, ownerA, func(Inventory) error { t.Fatal("partial custody attested absence"); return nil }); err == nil {
		t.Fatal("incomplete custody accepted")
	}
}
