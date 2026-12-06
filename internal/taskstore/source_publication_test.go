package taskstore

import (
	"context"
	"testing"
)

func TestInitialSourcePublicationRequiresBothActualImmutableImportReceipts(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	configs := sourceConfigsFixture()
	configs.Binding.SourceOwner = "original"
	configs.Binding.TargetAccount = "original"
	if _, err := s.VerifyInitialSourcePublication(ctx, "original", configs.Binding.IdentitySHA256, configs.Binding.ManifestSHA256); err == nil {
		t.Fatal("missing source publication accepted")
	}
	if _, err := s.ImportConfigsOnce(ctx, configs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyInitialSourcePublication(ctx, "original", configs.Binding.IdentitySHA256, configs.Binding.ManifestSHA256); err == nil {
		t.Fatal("catalogue alone declared complete")
	}
	settings := sourceSettingsFixture()
	settings.Binding = configs.Binding
	if _, err := s.ImportSourceSettingsOnce(ctx, settings); err != nil {
		t.Fatal(err)
	}
	proof, err := s.VerifyInitialSourcePublication(ctx, "original", configs.Binding.IdentitySHA256, configs.Binding.ManifestSHA256)
	if err != nil || proof.CatalogSHA256 == "" || proof.SettingsSHA256 == "" || proof.Configs != len(configs.Rows)+1 {
		t.Fatal("actual source publication", err)
	}
	if _, err = s.VerifyInitialSourcePublication(ctx, "another-original", configs.Binding.IdentitySHA256, configs.Binding.ManifestSHA256); err == nil {
		t.Fatal("source owner replaced")
	}
	if _, err = s.db.Exec(`UPDATE configs SET value='{}' WHERE id='catalog'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyInitialSourcePublication(ctx, "original", configs.Binding.IdentitySHA256, configs.Binding.ManifestSHA256); err == nil {
		t.Fatal("changed initial target adopted")
	}
}
