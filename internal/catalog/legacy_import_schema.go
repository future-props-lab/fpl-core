package catalog

// Metadata only, extracted from frozen Models migration registry at source
// ef9839797833729c62b7e01eadba1ae323ec03dd. Every checksum was also compared
// with the corresponding unmodified SQL constant; no business data is embedded.
const LegacyModelsSourceRevision = "ef9839797833729c62b7e01eadba1ae323ec03dd"
const LegacyModelsSchemaVersion = 22

type LegacyMigration struct {
	Position int    `json:"position"`
	Service  string `json:"service"`
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
}

func LegacyModelsLedger() []LegacyMigration {
	return []LegacyMigration{
		{0, "models", "0001_account_defaults", "2608ed5736132b89baa528eb46d55d59db385a140f6d2471ac6c436eb35d296f"},
		{1, "models", "0002_model_capabilities", "b5d05236cb4823486e0a345ce87987cadee396b4fcf40ee5e7e9dcf0692b4857"},
		{2, "models", "0003_catalog_provisioning", "19d903dd6205599c953a9e069630278760f729e3bd3da8a8ecc609c8cf1e9045"},
		{3, "models", "0004_role_templates", "8a40904122d52d0ec5bf2f3de6797e33c8360f86632a7a99e4bfb736c3e069a5"},
		{4, "models", "0005_quota_policy", "080d9a7140668e1e3c0f29d04594d68db95d28c7b8cdb68e25812460891bb9c7"},
		{5, "models", "0006_task_authorizations", "cdd0626a0bb4e28b0348a7bf289e1884616f8590d4497eea6da6ae70e7cf96ca"},
		{6, "models", "0007_governance", "dd3bcff40a0f60d743165ff3c29667b4a6a5ec35d57f20ed05565d92cc9f741f"},
		{7, "models", "0008_native_models", "57137f43034ad61d31c4132b61c52ccdb5c44c84390b440e63584f23a1626eca"},
		{8, "models", "0009_audit_delivery", "55d4563473d09ef091a00ddb0401647442ed334ddd4ff2324d78cd509ad5bfa0"},
		{9, "models", "0010_integration_capacity", "093b892dc9c16aaac25c653c5f04e4937a70a8560db21f3e75985a4019ae56f8"},
		{10, "models", "0011_demo_installations", "d424f7c729232ac3b31e540e34e84ea8625f0a6c58dd576fb5d338442e327be1"},
		{11, "models", "0012_native_result_retention", "be2fad745bb9e47e10aaa9db46b76d651ff38023b1b93f60592478874fa54dff"},
		{12, "models", "0013_annotation_transcription_receipts", "c82d5b2df8639b5b08b8de0b596d5851309cc6e1cf65a07f5f60d14a1a9509be"},
		{13, "models", "0014_models_import_receipts", "cae98c3b4b29112740fe4bb6fdfcba2a46eeb01dcd46c8019df9c7c2fe097fa2"},
		{14, "models", "0015_policy_creation_timestamps", "227b0a3199e1b73e34c5e13608c902ace1119828b482916f3dfc3f6b9898f7f1"},
		{15, "models", "0016_galgame_transcription_receipts", "138690ef5128d9dfb54c457162a4bc092a7cfda2cb8fde54037ada9021a9185a"},
		{16, "models", "0017_visual_provider_dispatch", "414c52dd2f49052ebc1f7cacfbfaacceafc367fdf9ac79902baaf8583bed6b21"},
		{17, "models", "0018_visual_model_reviews", "3cd0f767a5aa12745e73bc55feb2b07a578d6d7e1f2150ed105bb041d8a8f4bb"},
		{18, "models", "0019_visual_assistant_model_runs", "033dbfd798035df287a719a29bf01cbbe3bcdfdc8368f9df98eedc8402b69bc6"},
		{19, "models", "0020_visual_assistant_attribution", "b77b5fc7756bf95c46f54f50234e6ea86927c3adf1b3634de9b1d3c44336669b"},
		{20, "models", "0021_retire_visual_conversations", "4a07b0e46e7e9903520366b5771059530bc3e7063231ca3e8a91e00e9a9af62f"},
		{21, "models", "0022_video_enhancement", "936643ad5ed65d9093056f9bbded82e04961d552f1f2b10ead48ab4eecfa423b"},
	}
}

// LegacyModelsColumns describes only catalog-owned input tables, never jobs.
func LegacyModelsColumns() map[string][]string {
	return map[string][]string{
		"model_suppliers":        {"id", "owner_user_id", "name", "sort_order", "origin", "template_key", "created_at", "updated_at"},
		"model_providers":        {"id", "owner_user_id", "origin", "template_key", "name", "supplier_id", "kind", "base_url", "api_key_ciphertext", "enabled", "sort_order", "created_at", "updated_at"},
		"model_entries":          {"id", "owner_user_id", "provider_id", "origin", "template_key", "slug", "label", "description", "capabilities", "categories", "enabled", "sort_order", "created_at", "updated_at"},
		"model_catalog_state":    {"id", "revision", "updated_at"},
		"model_account_defaults": {"owner_user_id", "model_ids", "revision", "created_at", "updated_at"},
	}
}
