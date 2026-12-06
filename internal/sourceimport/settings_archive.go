package sourceimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

const settingsArchiveDirectory = ".source-settings-maintenance-v1"
const settingsArchiveLimit = 24 << 20

var settingsArchiveLocks lockset.Locker

type SettingsArchiveScope struct {
	Source            CredentialsFingerprint
	MaintenanceDomain string
}

func (SettingsArchiveScope) MarshalJSON() ([]byte, error) { return nil, settingsInvalid() }
func (SettingsArchiveScope) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private maintenance settings scope>")
}

type SettingsArchive struct {
	Root              string
	MaintenanceCipher *secrets.Cipher
	CheckMaintenance  func(context.Context, SettingsArchiveScope) error
}

func (SettingsArchive) MarshalJSON() ([]byte, error) { return nil, settingsInvalid() }
func (SettingsArchive) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private maintenance settings archive>")
}

type settingsArchivePlain struct {
	Version int                    `json:"version"`
	Source  CredentialsFingerprint `json:"source"`
	Raw     []byte                 `json:"raw"`
	Typed   json.RawMessage        `json:"typed"`
}
type settingsArchiveWire struct {
	Version    int                    `json:"version"`
	Kind       string                 `json:"kind"`
	Source     CredentialsFingerprint `json:"source"`
	Domain     string                 `json:"maintenance_domain"`
	PlainSHA   string                 `json:"plain_sha256"`
	Ciphertext string                 `json:"ciphertext"`
}
type SettingsArchiveReceipt struct {
	archive SettingsArchive
	scope   SettingsArchiveScope
	sha     string
}

func (SettingsArchiveReceipt) MarshalJSON() ([]byte, error) { return nil, settingsInvalid() }
func (*SettingsArchiveReceipt) UnmarshalJSON([]byte) error  { return settingsInvalid() }
func (SettingsArchiveReceipt) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private verified settings archive>")
}
func (r SettingsArchiveReceipt) Fingerprint() string            { return r.sha }
func (r SettingsArchiveReceipt) Source() CredentialsFingerprint { return r.scope.Source }
func (r SettingsArchiveReceipt) MaintenanceDomain() string      { return r.scope.MaintenanceDomain }
func settingsArchiveInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func (a SettingsArchive) scope(source CredentialsFingerprint) (SettingsArchiveScope, error) {
	if a.CheckMaintenance == nil || !credentialsDigest(source.ConfigSHA256) || !credentialsDigest(source.ManifestSHA256) || source.SourceRevision != CredentialsSourceRevision {
		return SettingsArchiveScope{}, settingsInvalid()
	}
	domain, err := a.MaintenanceCipher.SourceImportDomain()
	if err != nil {
		return SettingsArchiveScope{}, settingsInvalid()
	}
	return SettingsArchiveScope{source, domain}, nil
}
func settingsArchiveDecode(raw []byte, scope SettingsArchiveScope, cipher *secrets.Cipher) (settingsArchivePlain, error) {
	var out settingsArchivePlain
	var wire settingsArchiveWire
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&wire) != nil || d.Decode(new(any)) != io.EOF || wire.Version != 1 || wire.Kind != "maintenance-source-settings" || wire.Source != scope.Source || wire.Domain != scope.MaintenanceDomain {
		return out, settingsInvalid()
	}
	canonical, _ := jsonio.Bytes(wire)
	if !bytes.Equal(canonical, raw) {
		return out, settingsInvalid()
	}
	plain, err := cipher.Decrypt(wire.Ciphertext)
	if err != nil || credentialsSHA([]byte(plain)) != wire.PlainSHA {
		return out, settingsInvalid()
	}
	d = json.NewDecoder(strings.NewReader(plain))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || out.Version != 1 || out.Source != scope.Source || int64(len(out.Raw)) != scope.Source.ConfigBytes || credentialsSHA(out.Raw) != scope.Source.ConfigSHA256 || !json.Valid(out.Typed) {
		return out, settingsInvalid()
	}
	return out, nil
}
func (a SettingsArchive) read(ctx context.Context, scope SettingsArchiveScope) (settingsArchivePlain, string, bool, error) {
	var empty settingsArchivePlain
	d, err := privatefile.OpenDirectory(a.Root, settingsArchiveDirectory, false)
	if os.IsNotExist(err) {
		return empty, "", false, nil
	}
	if err != nil {
		return empty, "", false, settingsInvalid()
	}
	defer d.Close()
	frozen, err := d.Child("frozen", false)
	if err != nil {
		return empty, "", false, settingsInvalid()
	}
	defer frozen.Close()
	f, err := frozen.Open("archive.json", settingsArchiveLimit)
	if err != nil {
		return empty, "", false, settingsInvalid()
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || before.Mode().Perm() != 0600 {
		return empty, "", false, settingsInvalid()
	}
	raw, err := io.ReadAll(io.LimitReader(f, settingsArchiveLimit+1))
	if err != nil || len(raw) > settingsArchiveLimit || int64(len(raw)) != before.Size() {
		return empty, "", false, settingsInvalid()
	}
	if err = ctx.Err(); err != nil {
		return empty, "", false, err
	}
	plain, err := settingsArchiveDecode(raw, scope, a.MaintenanceCipher)
	if err != nil {
		return empty, "", false, err
	}
	current, err := frozen.Open("archive.json", settingsArchiveLimit)
	if err != nil {
		return empty, "", false, settingsInvalid()
	}
	defer current.Close()
	after, err := current.Stat()
	if err != nil || !settingsArchiveSameVersion(before, after) {
		return empty, "", false, settingsInvalid()
	}
	return plain, credentialsSHA(raw), true, nil
}
func (r SettingsArchiveReceipt) Verify(ctx context.Context) error {
	scope, err := r.archive.scope(r.scope.Source)
	if err != nil || scope != r.scope || r.sha == "" {
		return settingsInvalid()
	}
	if err = r.archive.CheckMaintenance(ctx, scope); err != nil {
		return err
	}
	plain, hash, found, err := r.archive.read(ctx, scope)
	defer clear(plain.Raw)
	defer clear(plain.Typed)
	if err != nil || !found || hash != r.sha {
		return settingsInvalid()
	}
	return r.archive.CheckMaintenance(ctx, scope)
}

// Write archives all source values once under an explicitly supplied maintenance
// key. No account identifier, account key or ordinary settings endpoint is used.
func (a SettingsArchive) Write(ctx context.Context, snapshot SettingsSnapshot) (SettingsArchiveReceipt, error) {
	if snapshot.state == nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	snapshot.state.mu.RLock()
	if len(snapshot.state.raw) == 0 {
		snapshot.state.mu.RUnlock()
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	source := snapshot.state.source
	sourceRoot := snapshot.state.root
	raw := append([]byte(nil), snapshot.state.raw...)
	typed := append([]byte(nil), snapshot.state.typed...)
	snapshot.state.mu.RUnlock()
	defer clear(raw)
	defer clear(typed)
	root, err := privatefile.CheckRoot(a.Root)
	if err != nil || settingsArchiveInside(sourceRoot, root) || settingsArchiveInside(root, sourceRoot) {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	a.Root = root
	scope, err := a.scope(source)
	if err != nil {
		return SettingsArchiveReceipt{}, err
	}
	if err = a.CheckMaintenance(ctx, scope); err != nil {
		return SettingsArchiveReceipt{}, err
	}
	unlock, err := settingsArchiveLocks.Acquire(ctx, root)
	if err != nil {
		return SettingsArchiveReceipt{}, err
	}
	defer unlock()
	prior, hash, found, err := a.read(ctx, scope)
	if err != nil {
		return SettingsArchiveReceipt{}, err
	}
	if found {
		defer clear(prior.Raw)
		defer clear(prior.Typed)
		if !bytes.Equal(prior.Raw, raw) || !bytes.Equal(prior.Typed, typed) {
			return SettingsArchiveReceipt{}, settingsInvalid()
		}
		receipt := SettingsArchiveReceipt{a, scope, hash}
		return receipt, a.CheckMaintenance(ctx, scope)
	}
	body, err := jsonio.Bytes(settingsArchivePlain{1, source, raw, typed})
	if err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	defer clear(body)
	encoded, err := a.MaintenanceCipher.Encrypt(string(body))
	if err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	wire, err := jsonio.Bytes(settingsArchiveWire{1, "maintenance-source-settings", source, scope.MaintenanceDomain, credentialsSHA(body), encoded})
	if err != nil || len(wire) > settingsArchiveLimit {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	if err = a.CheckMaintenance(ctx, scope); err != nil {
		return SettingsArchiveReceipt{}, err
	}
	d, err := privatefile.OpenDirectory(root, settingsArchiveDirectory, true)
	if err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	defer d.Close()
	name := "incoming-" + uuid.NewString()
	stage, err := d.Child(name, true)
	if err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	defer stage.Close()
	if _, err = stage.Replace(ctx, "archive.json", bytes.NewReader(wire), settingsArchiveLimit, func(old *os.File) error {
		if old != nil {
			return settingsInvalid()
		}
		return nil
	}); err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	if err = d.PublishDirectory(ctx, name, "frozen", func() error { return a.CheckMaintenance(ctx, scope) }); err != nil {
		return SettingsArchiveReceipt{}, settingsInvalid()
	}
	receipt := SettingsArchiveReceipt{a, scope, credentialsSHA(wire)}
	return receipt, receipt.Verify(ctx)
}

// VerifyExisting independently checks the existing complete maintenance archive
// and its encryption domain. A hash/DTO cannot manufacture a receipt, and this
// operation never initializes a missing archive or reopens source configuration.
func (a SettingsArchive) VerifyExisting(ctx context.Context, source CredentialsFingerprint, expectedSHA string) error {
	if !credentialsDigest(expectedSHA) {
		return settingsInvalid()
	}
	scope, err := a.scope(source)
	if err != nil {
		return err
	}
	if err = a.CheckMaintenance(ctx, scope); err != nil {
		return err
	}
	plain, hash, found, err := a.read(ctx, scope)
	defer clear(plain.Raw)
	defer clear(plain.Typed)
	if err != nil || !found || hash != expectedSHA {
		return settingsInvalid()
	}
	return a.CheckMaintenance(ctx, scope)
}
