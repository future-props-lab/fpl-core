// fpl-migrate-core is an explicit offline component stager. It does not initialize
// roots, create keys/accounts, activate accounts, start services or replay work.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

var errStage = errors.New("component staging unconfirmed")

// Nested public reader DTOs retain their published Go JSON field names. The
// private request is an explicit approval input, never output or a grant to map
// one source owner into another account. Source and target IDs must be equal.
type stageRequest struct {
	SchemaVersion           int                             `json:"schema_version"`
	CoreRoot                string                          `json:"core_root"`
	IdentitySourceSHA256    string                          `json:"identity_source_sha256"`
	SourceOwner             string                          `json:"source_owner"`
	TargetAccount           string                          `json:"target_account"`
	Catalog                 catalog.LegacyReadRequest       `json:"catalog"`
	Credentials             sourceimport.CredentialsRequest `json:"credentials"`
	MaintenanceKeyDirectory string                          `json:"maintenance_key_directory"`
	SettingsArchiveRoot     string                          `json:"settings_archive_root"`
}

func (stageRequest) Format(s fmt.State, _ rune) { io.WriteString(s, "[private staging request]") }

type componentResult struct {
	State            string `json:"state"`
	Fingerprint      string `json:"fingerprint,omitempty"`
	ConfigCount      int    `json:"config_count,omitempty"`
	Suppliers        int    `json:"supplier_count,omitempty"`
	Providers        int    `json:"provider_count,omitempty"`
	Models           int    `json:"model_count,omitempty"`
	Credentials      int    `json:"credential_count,omitempty"`
	RetiredProviders int    `json:"retired_provider_count,omitempty"`
}
type stageReport struct {
	State              string          `json:"state"`
	Activated          bool            `json:"activated"`
	Code               string          `json:"code,omitempty"`
	Catalog            componentResult `json:"catalog"`
	Settings           componentResult `json:"settings"`
	MaintenanceArchive componentResult `json:"maintenance_archive"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Stdout))
}
func run(ctx context.Context, args []string, out io.Writer) int {
	if len(args) > 0 && args[0] == "stage-integrations" {
		return runStageIntegrations(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "preserve-history" {
		return runPreserveHistory(ctx, args[1:], out)
	}
	report := stageReport{State: "blocked", Catalog: componentResult{State: "not_started"}, Settings: componentResult{State: "not_started"}, MaintenanceArchive: componentResult{State: "not_started"}}
	code := 1
	defer func() { _ = json.NewEncoder(out).Encode(report) }()
	if len(args) == 0 || args[0] != "stage-catalog-settings" {
		report.Code = "invalid_arguments"
		return code
	}
	flags := flag.NewFlagSet("stage-catalog-settings", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var path string
	flags.StringVar(&path, "request", "", "explicit private approved JSON request")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || path == "" {
		report.Code = "invalid_arguments"
		return code
	}
	request, held, err := readRequest(path)
	if err != nil {
		report.Code = "request_rejected"
		return code
	}
	defer held.Close()
	if err = stage(ctx, request, held.Check, &report); err != nil {
		if report.Code == "" {
			report.Code = "stage_unconfirmed"
		}
		if report.Catalog.State != "not_started" || report.Settings.State != "not_started" || report.MaintenanceArchive.State != "not_started" {
			report.State = "unconfirmed"
		}
		return code
	}
	report.State = "staged"
	report.Code = ""
	return 0
}

func stage(ctx context.Context, r stageRequest, requestCheck func() error, out *stageReport) (resultErr error) {
	out.Code = "request_scope_rejected"
	if err := validateRequest(r); err != nil {
		return err
	}
	if err := requestCheck(); err != nil {
		return err
	}
	// Profile takes the service lifecycle lock itself. No caller lock is nested.
	out.Code = "profile_rejected"
	profile, err := tenants.OpenSourceImportProfile(ctx, r.CoreRoot, r.TargetAccount, r.IdentitySourceSHA256)
	if err != nil {
		return errStage
	}
	defer func() {
		if profile.Close() != nil {
			resultErr = errStage
			out.Code = "profile_close_unconfirmed"
		}
	}()
	out.Code = "source_catalog_rejected"
	models, err := catalog.ReadLegacySnapshot(ctx, r.Catalog)
	if err != nil {
		return errStage
	}
	if err = models.VerifySourceMember(ctx, r.SourceOwner, r.Catalog.Manifest.SHA256, r.IdentitySourceSHA256); err != nil {
		return errStage
	}
	out.Code = "source_credentials_rejected"
	credentials, err := sourceimport.ReadCredentials(ctx, r.Credentials)
	if err != nil {
		return errStage
	}
	defer credentials.Close() // This private capability is never shared/closed by callers.
	out.Code = "source_settings_rejected"
	settings, err := sourceimport.ReadSettings(ctx, r.Credentials)
	if err != nil {
		return errStage
	}
	defer settings.Close()
	fingerprint := credentials.Fingerprint()
	expected := sourceimport.CredentialsFingerprint{SourceRevision: r.Credentials.SourceRevision, ManifestSHA256: r.Credentials.Manifest.SHA256, ConfigSHA256: r.Credentials.Config.SHA256, ConfigBytes: r.Credentials.Config.Bytes}
	if fingerprint != expected || settings.Fingerprint() != expected {
		return errStage
	}
	out.Code = "maintenance_rejected"
	maintenance, err := openHeld(filepath.Join(r.MaintenanceKeyDirectory, "secret.key"), 128)
	if err != nil {
		return errStage
	}
	defer maintenance.Close()
	archiveRoot, err := openHeldDirectory(r.SettingsArchiveRoot)
	if err != nil {
		return errStage
	}
	defer archiveRoot.Close()
	// Only Load, never Initialize: a missing maintenance key cannot become a new
	// encryption domain for an old archive. Compare against the held exact bytes.
	maintenanceCipher, err := secrets.Load(r.MaintenanceKeyDirectory)
	if err != nil {
		return errStage
	}
	raw, err := maintenance.Read()
	if err != nil {
		return errStage
	}
	heldCipher, decodeErr := secrets.DecodeKey(string(raw))
	clear(raw)
	if decodeErr != nil {
		return errStage
	}
	domain, err := maintenanceCipher.SourceImportDomain()
	if err != nil {
		return errStage
	}
	heldDomain, err := heldCipher.SourceImportDomain()
	if err != nil || domain != heldDomain {
		return errStage
	}
	// No real source ciphertext is decrypted for domain separation. ReadCredentials
	// just created a valid, privately owned capability; only this function closes it.
	challenge, err := maintenanceCipher.Encrypt("fpl-maintenance-source-domain-separation-v1")
	if err != nil {
		return errStage
	}
	if _, err = credentials.Decrypt(challenge); err == nil {
		return errStage
	}
	if credentials.Fingerprint() != expected {
		return errStage
	}
	baseCheck := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if requestCheck() != nil || maintenance.Check() != nil || archiveRoot.Check() != nil {
			return errStage
		}
		if credentials.Fingerprint() != expected || settings.Fingerprint() != expected {
			return errStage
		}
		if err := models.VerifySourceMember(ctx, r.SourceOwner, r.Catalog.Manifest.SHA256, r.IdentitySourceSHA256); err != nil {
			return errStage
		}
		return profile.CheckStaging(ctx)
	}
	return profile.WithStores(ctx, func(store *taskstore.Store, cipher *secrets.Cipher, _ *integrationstorage.Store) error {
		targetDomain, err := cipher.SourceImportDomain()
		if err != nil || targetDomain == domain {
			return errStage
		}
		if err = baseCheck(ctx); err != nil {
			return err
		}
		checkBinding := func(ctx context.Context, b taskstore.SourceCatalogBinding) error {
			if b.SourceOwner != r.SourceOwner || b.TargetAccount != r.TargetAccount || b.SourceRevision != r.Catalog.SourceRevision || b.ManifestSHA256 != r.Catalog.Manifest.SHA256 || b.IdentitySHA256 != r.IdentitySourceSHA256 || b.ModelsSHA256 != r.Catalog.Models.SHA256 || b.CredentialsSHA256 != r.Credentials.Config.SHA256 || b.TargetKeyDomain != targetDomain {
				return errStage
			}
			if _, err := b.Fingerprint(); err != nil {
				return errStage
			}
			actual, err := cipher.SourceImportDomain()
			if err != nil || actual != targetDomain {
				return errStage
			}
			return baseCheck(ctx)
		}
		archive := sourceimport.SettingsArchive{Root: r.SettingsArchiveRoot, MaintenanceCipher: maintenanceCipher, CheckMaintenance: func(ctx context.Context, s sourceimport.SettingsArchiveScope) error {
			if s.Source != expected || s.MaintenanceDomain != domain {
				return errStage
			}
			return baseCheck(ctx)
		}}
		// Validate scope/key separation before the first component write. Each
		// component then retains its own immutable intent/receipt across retries.
		out.Code = "catalog_unconfirmed"
		out.Catalog.State = "unconfirmed"
		cat, err := (catalog.SourceCatalogImporter{Store: store, Cipher: cipher, CheckStaging: checkBinding}).Import(ctx, models, r.SourceOwner, r.TargetAccount, credentials)
		if cat.State != "" {
			out.Catalog = componentResult{State: cat.State, Fingerprint: cat.Storage.InputSHA256, ConfigCount: cat.Storage.ConfigCount, Suppliers: cat.Suppliers, Providers: cat.Providers, Models: cat.Models, Credentials: cat.Credentials, RetiredProviders: cat.RetiredProviders}
		}
		if err != nil {
			return errStage
		}
		out.Code = "maintenance_archive_unconfirmed"
		out.MaintenanceArchive.State = "unconfirmed"
		receipt, err := archive.Write(ctx, settings)
		out.MaintenanceArchive.Fingerprint = receipt.Fingerprint()
		if err != nil {
			return errStage
		}
		out.MaintenanceArchive = componentResult{State: "staged", Fingerprint: receipt.Fingerprint()}
		out.Code = "settings_unconfirmed"
		out.Settings.State = "unconfirmed"
		set, err := (catalog.SourceSettingsImporter{Store: store, PersonalCipher: cipher, CheckStaging: checkBinding}).Import(ctx, models, r.SourceOwner, r.TargetAccount, settings, receipt)
		if set.State != "" {
			out.Settings = componentResult{State: set.State, Fingerprint: set.Storage.InputSHA256}
		}
		if err != nil {
			return errStage
		}
		out.Code = "final_staging_unconfirmed"
		return baseCheck(ctx)
	})
}

func validateRequest(r stageRequest) error {
	if r.SchemaVersion != 1 || r.SourceOwner == "" || r.SourceOwner != r.TargetAccount || r.IdentitySourceSHA256 != r.Catalog.Identity.SHA256 {
		return errStage
	}
	if r.Catalog.SourceRevision != catalog.LegacyModelsSourceRevision || r.Credentials.SourceRevision != r.Catalog.SourceRevision || r.Catalog.SnapshotRoot != r.Credentials.SnapshotRoot {
		return errStage
	}
	if r.Catalog.Manifest.Path != r.Credentials.Manifest.Path || r.Catalog.Manifest.Bytes != r.Credentials.Manifest.Bytes || r.Catalog.Manifest.SHA256 != r.Credentials.Manifest.SHA256 {
		return errStage
	}
	for _, path := range []string{r.CoreRoot, r.Catalog.SnapshotRoot, r.Catalog.TempDir, r.MaintenanceKeyDirectory, r.SettingsArchiveRoot} {
		if !filepath.IsAbs(path) {
			return errStage
		}
		exact, err := privatefile.CheckRoot(path)
		if err != nil || path != exact {
			return errStage
		}
	}
	// The credential reader independently verifies the approved fixed manifest
	// entry. This comparison also forbids declarations pointing at equal bytes
	// from a different directory or a second snapshot.
	if r.Credentials.Config.Path != filepath.Join(r.Catalog.SnapshotRoot, "backend", "config.toml") {
		return errStage
	}
	accounts := filepath.Join(r.CoreRoot, "accounts")
	for _, protected := range []string{r.Catalog.SnapshotRoot, r.Catalog.TempDir, accounts} {
		if overlaps(r.SettingsArchiveRoot, protected) || overlaps(r.MaintenanceKeyDirectory, protected) {
			return errStage
		}
	}
	if overlaps(r.CoreRoot, r.Catalog.SnapshotRoot) || overlaps(r.CoreRoot, r.Catalog.TempDir) || overlaps(r.Catalog.TempDir, r.Catalog.SnapshotRoot) {
		return errStage
	}
	return nil
}
func overlaps(a, b string) bool {
	inside := func(root, path string) bool {
		r, e := filepath.Rel(root, path)
		return e == nil && (r == "." || r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)))
	}
	return inside(a, b) || inside(b, a)
}

// heldInput binds private request/key bytes and its parent without replacing,
// creating or chmodding either. No filename or content is emitted on failure.
type heldInput struct {
	file, dir     *os.File
	path          string
	info, dirInfo os.FileInfo
	limit         int64
	hash          [32]byte
}

func openHeldDirectory(path string) (*heldInput, error) {
	canonical, err := privatefile.CheckRoot(path)
	if err != nil || canonical != path {
		return nil, errStage
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, errStage
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, errStage
	}
	h := &heldInput{dir: f, path: path, dirInfo: info}
	if h.Check() != nil {
		h.Close()
		return nil, errStage
	}
	return h, nil
}
func openHeld(path string, limit int64) (*heldInput, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errStage
	}
	h, err := openHeldDirectory(filepath.Dir(path))
	if err != nil {
		return nil, errStage
	}
	h.path = path
	h.limit = limit
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		h.Close()
		return nil, errStage
	}
	h.file = f
	h.info, err = f.Stat()
	if err != nil || !singlePrivate(h.info) || h.info.Size() > limit {
		h.Close()
		return nil, errStage
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, limit+1))
	if err != nil || int64(len(raw)) > limit {
		h.Close()
		return nil, errStage
	}
	h.hash = sha256.Sum256(raw)
	clear(raw)
	if h.Check() != nil {
		h.Close()
		return nil, errStage
	}
	return h, nil
}
func singlePrivate(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Nlink == 1 && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0
}
func (h *heldInput) Check() error {
	dirPath := h.path
	if h.file != nil {
		dirPath = filepath.Dir(h.path)
	}
	d, err := os.Lstat(dirPath)
	if err != nil || !d.IsDir() || d.Mode() != h.dirInfo.Mode() || !os.SameFile(d, h.dirInfo) {
		return errStage
	}
	held, err := h.dir.Stat()
	if err != nil || !os.SameFile(d, held) {
		return errStage
	}
	canonical, err := privatefile.CheckRoot(dirPath)
	if err != nil || canonical != dirPath {
		return errStage
	}
	if h.file == nil {
		return nil
	}
	info, err := os.Lstat(h.path)
	if err != nil || !singlePrivate(info) || !os.SameFile(info, h.info) || info.Size() != h.info.Size() || !info.ModTime().Equal(h.info.ModTime()) {
		return errStage
	}
	held, err = h.file.Stat()
	if err != nil || !singlePrivate(held) || !os.SameFile(info, held) {
		return errStage
	}
	raw, err := io.ReadAll(io.NewSectionReader(h.file, 0, h.limit+1))
	defer clear(raw)
	if err != nil || sha256.Sum256(raw) != h.hash {
		return errStage
	}
	return nil
}
func (h *heldInput) Read() ([]byte, error) {
	if h.Check() != nil {
		return nil, errStage
	}
	return io.ReadAll(io.NewSectionReader(h.file, 0, h.limit+1))
}
func (h *heldInput) Close() {
	if h.file != nil {
		h.file.Close()
	}
	if h.dir != nil {
		h.dir.Close()
	}
}

func readRequest(path string) (stageRequest, *heldInput, error) {
	var result stageRequest
	held, err := openHeld(path, 1<<20)
	if err != nil {
		return result, nil, errStage
	}
	fail := func() (stageRequest, *heldInput, error) { held.Close(); return stageRequest{}, nil, errStage }
	raw, err := held.Read()
	if err != nil || !utf8.Valid(raw) {
		return fail()
	}
	defer clear(raw)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if uniqueRequest(d, 0) != nil {
		return fail()
	}
	if _, err = d.Token(); err != io.EOF {
		return fail()
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&result) != nil || held.Check() != nil {
		return fail()
	}
	return result, held, nil
}
func uniqueRequest(d *json.Decoder, depth int) error {
	if depth > 12 {
		return errStage
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return errStage
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '{' {
		return errStage
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		s, ok := key.(string)
		s = strings.ToLower(s)
		if err != nil || !ok || seen[s] {
			return errStage
		}
		seen[s] = true
		if uniqueRequest(d, depth+1) != nil {
			return errStage
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') {
		return errStage
	}
	return nil
}
