package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func retiredTestID(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n) }

// Synthetic inventory with the same 22/73/8 partition as the approved source,
// without copying any real ID, label, URL, account value or credential.
func retiredFixture(t *testing.T) legacySnapshotWire {
	t.Helper()
	wire := legacyFixtureWire(t)
	wire.Providers = wire.Providers[1:]
	wire.Entries = []json.RawMessage{}
	source, _ := legacyTestCiphers(t)
	row := func(id string) legacyCatalogRow {
		return legacyCatalogRow{ID: id, Owner: legacyOwner, Origin: "user", Order: 9007199254740993, CreatedAt: legacyDateValue, UpdatedAt: legacyDateValue}
	}
	defaults := map[string]string{}
	nextModel := 2000
	add := func(number int, kind string, models int, credential, enabled bool, capability, category string) {
		p := legacyProvider{legacyCatalogRow: row(retiredTestID(number)), Name: fmt.Sprintf("合成连接-%d", number), SupplierID: pointer(legacySupplierID), Kind: kind, BaseURL: "https://synthetic.invalid/v1", Enabled: enabled}
		p.Order += int64(number)
		if strings.HasPrefix(kind, "local_") {
			p.BaseURL = ""
		}
		if retiredCatalogKind(kind) {
			p.BaseURL = "wss://retired.synthetic.invalid/opaque"
			p.Origin = "role_template"
			p.Template = pointer(fmt.Sprintf("original-template-%d", number))
		}
		if credential {
			var e error
			p.Ciphertext, e = source.Encrypt(fmt.Sprintf("synthetic-private-%d", number))
			if e != nil {
				t.Fatal(e)
			}
		}
		wire.Providers = append(wire.Providers, legacyRaw(t, p))
		for i := 0; i < models; i++ {
			m := legacyEntry{legacyCatalogRow: row(retiredTestID(nextModel)), ProviderID: p.ID, Slug: fmt.Sprintf("model-%d", nextModel), Label: "中文历史模型", Description: "原始描述", Capabilities: []string{capability}, Categories: []string{category}, Enabled: true}
			m.Order += int64(i)
			nextModel++
			if number == 100 && i == 0 {
				defaults["chat"] = m.ID
			}
			if number == 200 && i == 0 {
				defaults["image_generation"] = m.ID
				m.Categories = []string{"historic-category", "image_generation"}
				m.Enabled = false
			}
			if number == 212 && i == 0 {
				defaults["audio_generation"] = m.ID
			}
			wire.Entries = append(wire.Entries, legacyRaw(t, m))
		}
	}
	add(100, "openai", 16, true, true, "chat", "text_generation")
	add(101, "openai", 16, true, true, "chat", "text_generation")
	add(102, "anthropic", 1, false, true, "chat", "text_generation")
	add(103, "anthropic", 1, false, true, "chat", "text_generation")
	add(104, "autodl_video", 14, true, true, "video_generation", "video_generation")
	add(105, "zealman_video", 2, false, true, "video_generation", "video_generation")
	add(106, "local_qwen_tts", 2, false, true, "speech_synthesis", "speech_synthesis")
	add(107, "local_zonos_tts", 1, false, true, "speech_synthesis", "speech_synthesis")
	for i, k := range []struct {
		kind, capability, category string
		models                     int
	}{
		{"senseaudio_image", "image_generation", "image_generation", 3}, {"senseaudio_video", "video_generation", "video_generation", 1}, {"senseaudio_asr", "speech_recognition", "speech_recognition", 1}, {"senseaudio_asr_pro", "speech_recognition", "speech_recognition", 1}, {"senseaudio_realtime", "voice", "end_to_end_speech", 1}, {"senseaudio_music", "audio_generation", "music_generation", 2}, {"senseaudio_sfx", "audio_generation", "music_generation", 1},
	} {
		for copy := 0; copy < 2; copy++ {
			n := 200 + i*2 + copy
			add(n, k.kind, k.models, n < 205, n%2 == 0, k.capability, k.category)
		}
	}
	wire.Defaults = []json.RawMessage{legacyRaw(t, legacyDefaults{Owner: legacyOwner, Models: defaults, Revision: 9007199254740994, CreatedAt: legacyDateValue, UpdatedAt: legacyDateValue})}
	return wire
}

func retiredPlan(t *testing.T, wire legacySnapshotWire) *LegacyImportPlan {
	t.Helper()
	s, e := DecodeLegacySnapshot(legacyRaw(t, wire))
	if e != nil {
		t.Fatal(e)
	}
	source, target := legacyTestCiphers(t)
	p, e := PlanLegacyImport(context.Background(), s, legacyOwner, source, target)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func retiredBlockers(p *LegacyImportPlan) map[string]int {
	out := map[string]int{}
	for _, v := range p.Summary().Blockers {
		out[v.Code] = v.Count
	}
	return out
}

func TestRetiredArchivePreservesAllSourceFactsAndSeparatesCredentialNamespaces(t *testing.T) {
	wire := retiredFixture(t)
	plan := retiredPlan(t, wire)
	s := plan.Summary()
	if s.Providers != 22 || s.Models != 73 || s.Credentials != 8 || s.ActiveProviders != 8 || s.ActiveModels != 53 || s.ActiveCredentials != 3 || s.RetiredProviders != 14 || s.RetiredModels != 20 || s.RetiredCredentials != 5 || s.RetiredDefaults != 2 {
		t.Fatalf("inventory partition differs: %#v", s)
	}
	b := retiredBlockers(plan)
	if b["provider_protocol_unsupported"] != 0 || b["model_capability_review_required"] != 0 || b["provider_endpoint_review_required"] != 0 || b["model_category_review_required"] != 0 || b["retired_archive_publication_required"] != 14 || b["account_full_import_gate_required"] != 1 || b["native_runtime_attestation_required"] != 2 || b["video_provider_driver_migration_required"] != 2 || b["video_model_driver_migration_required"] != 16 {
		t.Fatal("classification weakened execution/publication blockers", b)
	}
	var payload legacyImportPayload
	if json.Unmarshal(plan.payload, &payload) != nil || payload.FormatVersion != 2 {
		t.Fatal("new artifact version missing")
	}
	var archive retiredArchivePayload
	if json.Unmarshal(payload.RetiredArchive, &archive) != nil {
		t.Fatal("private archive missing")
	}
	if legacyHash(payload.RetiredArchive) != s.RetiredArchiveSHA256 || plan.RetiredArchive().Summary().SHA256 != s.RetiredArchiveSHA256 {
		t.Fatal("archive not bound to plan")
	}
	if archive.Policy != retiredCatalogPolicy || archive.State != "planned-readonly" || archive.Owner != legacyOwner || len(archive.CatalogStates) != 1 || archive.CatalogStates[0].Revision != 9007199254740993 || len(archive.DefaultRows) != 1 || archive.DefaultRows[0].Revision != 9007199254740994 {
		t.Fatal("source identity/revisions lost")
	}
	var originalDefaults legacyDefaults
	json.Unmarshal(wire.Defaults[0], &originalDefaults)
	if !reflect.DeepEqual(archive.DefaultRows[0], originalDefaults) {
		t.Fatal("original defaults rewritten")
	}
	oldProviders := map[string]legacyProvider{}
	oldModels := map[string]legacyEntry{}
	for _, raw := range wire.Providers {
		var p legacyProvider
		json.Unmarshal(raw, &p)
		oldProviders[p.ID] = p
	}
	for _, raw := range wire.Entries {
		var m legacyEntry
		json.Unmarshal(raw, &m)
		oldModels[m.ID] = m
	}
	source, target := legacyTestCiphers(t)
	retiredSecrets := 0
	disabled := 0
	for _, p := range archive.Providers {
		before := oldProviders[p.ID]
		if !reflect.DeepEqual(p.legacyCatalogRow, before.legacyCatalogRow) || p.Kind != before.Kind || p.Name != before.Name || p.BaseURL != before.BaseURL || p.Enabled != before.Enabled || !reflect.DeepEqual(p.SupplierID, before.SupplierID) {
			t.Fatal("retired metadata changed")
		}
		if !p.Enabled {
			disabled++
		}
		for _, m := range p.Models {
			if !reflect.DeepEqual(m, oldModels[m.ID]) {
				t.Fatal("raw category/order/disabled/model ID changed")
			}
		}
		if p.SourceCredentialPresent != (before.Ciphertext != "") {
			t.Fatal("credential absence misrepresented")
		}
		if p.Credential != nil {
			retiredSecrets++
			plain, e := target.Decrypt(p.Credential.Ciphertext)
			want, e2 := source.Decrypt(before.Ciphertext)
			if e != nil || e2 != nil || plain != want || p.Credential.Encryption != "fpl-account-fernet-v1" || p.Credential.Ciphertext == before.Ciphertext {
				t.Fatal("retired secret not protected by target key")
			}
		}
		if before.Ciphertext != "" && strings.Contains(string(plan.payload), before.Ciphertext) {
			t.Fatal("source ciphertext retained")
		}
	}
	if retiredSecrets != 5 || disabled != 7 || len(archive.Suppliers) != 1 || archive.Suppliers[0].Order != 9007199254740993 {
		t.Fatal("disabled/credential/supplier history lost")
	}
	doc, e := plan.Document()
	if e != nil {
		t.Fatal(e)
	}
	if len(doc.Providers) != 8 || len(doc.Defaults) != 1 || doc.Defaults["chat"] != originalDefaults.Models["chat"] {
		t.Fatal("retired defaults became executable or active default lost")
	}
	activeSecrets := 0
	for _, cfg := range payload.Configs {
		if strings.HasPrefix(cfg.ID, "credential:") {
			activeSecrets++
		}
		for _, p := range archive.Providers {
			if cfg.ID == "credential:"+credentialReference(p.ID) {
				t.Fatal("retired secret in execution namespace")
			}
			if cfg.ID == "connections" && strings.Contains(string(cfg.Value), p.ID) {
				t.Fatal("retired routing activated")
			}
		}
		if cfg.ID == "defaults" {
			var d map[string]Selection
			if json.Unmarshal(cfg.Value, &d) != nil || len(d) != 1 || d["chat"].ConnectionID != retiredTestID(100) {
				t.Fatal("runtime default routing retained retired model")
			}
		}
	}
	if activeSecrets != 3 || strings.Contains(string(plan.payload), "synthetic-private-") || strings.Contains(string(plan.payload), "unselected-bad-ciphertext") {
		t.Fatal("credential scope/cleartext leak")
	}
	public, _ := json.Marshal(plan.RetiredArchive())
	summary, _ := json.Marshal(plan)
	for _, raw := range []string{string(public), string(summary), fmt.Sprintf("%#v %+v", plan.RetiredArchive(), plan.RetiredArchive())} {
		if strings.Contains(raw, legacyOwner) || strings.Contains(raw, "合成连接") || strings.Contains(raw, "ciphertext") {
			t.Fatal("archive summary exposed private facts")
		}
	}
}

func TestActiveCatalogEditsDoNotModifyOrExecuteRetiredArchive(t *testing.T) {
	plan := retiredPlan(t, retiredFixture(t))
	before := string(plan.payload)
	archiveBefore := plan.RetiredArchive().Summary()
	c := fixture(t)
	doc, e := plan.Document()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Store.SaveConfig(context.Background(), "catalog", legacyRaw(t, doc), 0); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Mutate(context.Background(), "provider", "update", retiredTestID(100), "", Mutation{Expected: pointer[int64](1), Name: pointer("可编辑有效连接")}); e != nil {
		t.Fatal("active edit blocked by retired history", e)
	}
	if _, e = c.Mutate(context.Background(), "supplier", "delete", legacySupplierID, "", Mutation{Expected: pointer[int64](2)}); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"update", "delete"} {
		if _, e = c.Mutate(context.Background(), "provider", action, retiredTestID(200), "", Mutation{Expected: pointer[int64](3), Name: pointer("must fail")}); e == nil {
			t.Fatal("retired record acquired live mutation authority")
		}
	}
	if _, e = c.Mutate(context.Background(), "provider", "create", "", "", Mutation{Expected: pointer[int64](3), Name: pointer("retired"), Kind: pointer("senseaudio_image"), BaseURL: pointer("https://synthetic.invalid")}); e == nil {
		t.Fatal("retired public creation allowed")
	}
	if string(plan.payload) != before || plan.RetiredArchive().Summary() != archiveBefore {
		t.Fatal("active mutations rewrote immutable source archive")
	}
	tasks, e := c.Store.Tasks(context.Background(), false)
	if e != nil || len(tasks) != 0 {
		t.Fatal("catalog plan manufactured tasks")
	}
}

func TestRetiredClassificationDoesNotAdoptUnknownOrForeignKinds(t *testing.T) {
	wire := retiredFixture(t)
	var foreign legacyProvider
	json.Unmarshal(wire.Providers[0], &foreign)
	foreign.Kind = "senseaudio_music"
	wire.Providers[0] = legacyRaw(t, foreign)
	plan := retiredPlan(t, wire)
	if plan.Summary().ExcludedProviders != 1 || plan.Summary().RetiredProviders != 14 {
		t.Fatal("foreign retired rows adopted")
	}
	var unknown legacyProvider
	json.Unmarshal(wire.Providers[1], &unknown)
	unknown.Kind = "senseaudio_future"
	wire.Providers[1] = legacyRaw(t, unknown)
	plan = retiredPlan(t, wire)
	if retiredBlockers(plan)["provider_protocol_unsupported"] != 1 || plan.Summary().RetiredProviders != 14 {
		t.Fatal("unknown alias treated as retired or supported")
	}
	if retiredCatalogKind("SenseAudio_image") || retiredCatalogKind("senseaudio_image ") {
		t.Fatal("noncanonical aliases accepted")
	}
}

func TestRetiredCredentialsRemainStrictAndLocalEndpointsNeverGainDefaults(t *testing.T) {
	for _, scenario := range []string{"bad-retired-cipher", "wrong-source-key", "nil-target", "foreign-default", "local-url-and-key"} {
		t.Run(scenario, func(t *testing.T) {
			wire := retiredFixture(t)
			source, target := legacyTestCiphers(t)
			for i, raw := range wire.Providers {
				var p legacyProvider
				json.Unmarshal(raw, &p)
				if scenario == "bad-retired-cipher" && p.ID == retiredTestID(200) {
					p.Ciphertext = "private-invalid-cipher"
					wire.Providers[i] = legacyRaw(t, p)
				}
				if scenario == "local-url-and-key" && p.Kind == "local_qwen_tts" {
					p.BaseURL = "http://localhost:12345"
					p.Ciphertext, _ = source.Encrypt("local-private-key")
					wire.Providers[i] = legacyRaw(t, p)
				}
			}
			if scenario == "foreign-default" {
				var d legacyDefaults
				json.Unmarshal(wire.Defaults[0], &d)
				d.Owner = legacyOther
				wire.Defaults[0] = legacyRaw(t, d)
			}
			s, e := DecodeLegacySnapshot(legacyRaw(t, wire))
			if scenario == "foreign-default" {
				if e == nil {
					t.Fatal("foreign default adopted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if scenario == "wrong-source-key" {
				source = target
			}
			if scenario == "nil-target" {
				target = nil
			}
			p, e := PlanLegacyImport(context.Background(), s, legacyOwner, source, target)
			if scenario != "local-url-and-key" {
				if e == nil || p != nil {
					t.Fatal("invalid encryption accepted")
				}
				if strings.Contains(e.Error(), "private") {
					t.Fatal("cipher error leaked")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			b := retiredBlockers(p)
			if b["native_runtime_attestation_required"] != 2 || b["provider_endpoint_review_required"] != 1 || b["local_credential_review_required"] != 1 {
				t.Fatal("local conflict silently normalized", b)
			}
			d, _ := p.Document()
			for _, v := range d.Providers {
				if v.Kind == "local_qwen_tts" && v.BaseURL != "http://localhost:12345" {
					t.Fatal("local source endpoint rewritten")
				}
				if v.Kind == "local_zonos_tts" && v.BaseURL != "" {
					t.Fatal("local default URL invented")
				}
			}
		})
	}
}

func TestRetiredArchiveConcurrentReadersAndContextCancellation(t *testing.T) {
	plan := retiredPlan(t, retiredFixture(t))
	want := plan.RetiredArchive().Summary()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for j := 0; j < 10; j++ {
				a := plan.RetiredArchive()
				if a.Summary() != want {
					t.Error("archive mutated")
				}
				_, _ = json.Marshal(a)
				d, _ := plan.Document()
				d.Providers[0].Name = "detached"
			}
		})
	}
	wg.Wait()
	s, e := DecodeLegacySnapshot(legacyRaw(t, retiredFixture(t)))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source, target := legacyTestCiphers(t)
	if p, e := PlanLegacyImport(ctx, s, legacyOwner, source, target); e != context.Canceled || p != nil {
		t.Fatal("cancelled archive published")
	}
}

func TestRetiredArchiveFreezesOnlyWithThePrivateWholePlan(t *testing.T) {
	plan := retiredPlan(t, retiredFixture(t))
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "planned-catalog.json")
	if e = plan.WritePrivate(context.Background(), file); e != nil {
		t.Fatal(e)
	}
	st, e := os.Stat(file)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("private artifact permissions")
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	if legacyHash(raw) != plan.Summary().PlanSHA256 {
		t.Fatal("published artifact lost archive binding")
	}
	var payload legacyImportPayload
	if json.Unmarshal(raw, &payload) != nil || legacyHash(payload.RetiredArchive) != plan.RetiredArchive().Summary().SHA256 {
		t.Fatal("private archive not frozen with active projection")
	}
	if strings.Contains(string(raw), "synthetic-private-") || strings.Contains(string(raw), "unselected-bad-ciphertext") {
		t.Fatal("private artifact contains plaintext or foreign ciphertext")
	}
	if e = plan.WritePrivate(context.Background(), file); e == nil {
		t.Fatal("existing artifact overwritten")
	}
}
