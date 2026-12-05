package tenants

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Exact Core CLI owner marker; no path, account, runtime or instance is inferred
// from a foreign directory name. Unknown fields are rejected by sourceImportRead.
type sourceProfileOwner struct {
	Schema   int    `json:"schema_version"`
	Service  string `json:"service"`
	Runtime  string `json:"runtime"`
	Instance string `json:"instance"`
	Agents   bool   `json:"agent_runtime,omitempty"`
}

type sourceProfilePin struct {
	path      string
	file      *os.File
	info      os.FileInfo
	immutable bool
	digest    [32]byte
}

func (p *SourceImportProfile) addPin(relative string, immutable bool, limit int64) error {
	path := filepath.Join(p.root, relative)
	before, err := os.Lstat(path)
	if err != nil || before.Mode().Perm()&0077 != 0 {
		return ErrSourceProfileInvalid
	}
	var f *os.File
	if before.IsDir() {
		if _, err = privatefile.CheckRoot(path); err != nil {
			return ErrSourceProfileInvalid
		}
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	} else {
		if !sourceProfileSingleFile(before) {
			return ErrSourceProfileInvalid
		}
		if filepath.Dir(relative) == "." {
			f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
		} else {
			dir, openErr := privatefile.OpenDirectory(p.root, filepath.Dir(relative), false)
			if openErr != nil {
				return ErrSourceProfileInvalid
			}
			// DB files are held, not loaded or hashed. Their bytes legitimately change
			// during provider-owned imports; inode/type/permissions remain fixed.
			if !immutable {
				limit = 1<<63 - 1
			}
			f, err = dir.Open(filepath.Base(relative), limit)
			dir.Close()
		}
	}
	if err != nil {
		return ErrSourceProfileInvalid
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || info.Mode() != before.Mode() || (!info.IsDir() && !sourceProfileSingleFile(info)) || (immutable && info.Size() > limit) {
		f.Close()
		return ErrSourceProfileInvalid
	}
	pin := &sourceProfilePin{path: path, file: f, info: info, immutable: immutable}
	if immutable {
		data, readErr := io.ReadAll(io.NewSectionReader(f, 0, limit+1))
		if readErr != nil || int64(len(data)) > limit {
			f.Close()
			return ErrSourceProfileInvalid
		}
		pin.digest = sha256.Sum256(data)
	}
	p.pins = append(p.pins, pin)
	return nil
}

func (p *SourceImportProfile) readLast(out any) error {
	if sourceImportRead(p.pins[len(p.pins)-1].file, out) != nil {
		return ErrSourceProfileInvalid
	}
	return nil
}

func (p *SourceImportProfile) bindRoot(ctx context.Context) error {
	if err := p.addPin(".", false, 0); err != nil {
		return err
	}
	if err := p.addPin("owner.json", true, 4096); err != nil {
		return err
	}
	var owner sourceProfileOwner
	if p.readLast(&owner) != nil || owner.Schema != 1 || owner.Service != "fpl-core" || owner.Runtime != "go" || owner.Instance == "" {
		return ErrSourceProfileInvalid
	}
	return p.CheckStaging(ctx)
}

func (p *SourceImportProfile) bind(ctx context.Context, accountID, digest string) error {
	base := filepath.Join("accounts", key(accountID))
	for _, dir := range []string{"accounts", "provisioning", base, filepath.Join(base, "access"), filepath.Join(base, "state"), filepath.Join(base, "integrations")} {
		if err := p.addPin(dir, false, 0); err != nil {
			return err
		}
	}
	if err := p.addPin(filepath.Join("provisioning", sourceImportGateName), true, 4096); err != nil {
		return err
	}
	var gate sourceImportGate
	if p.readLast(&gate) != nil || !validSourceImportGate(gate) || gate.SourceSHA != digest {
		return ErrSourceProfileInvalid
	}
	if err := p.addPin(filepath.Join("provisioning", key(accountID)+".json"), true, 4096); err != nil {
		return err
	}
	var prepared intent
	if p.readLast(&prepared) != nil || prepared.Schema != 1 || prepared.AccountID != accountID || prepared.Status != "prepared" || prepared.MigrationSource != digest {
		return ErrSourceProfileInvalid
	}
	if err := p.addPin(filepath.Join(base, "profile.json"), true, 4096); err != nil {
		return err
	}
	var profile profile
	if p.readLast(&profile) != nil || profile.Schema != 1 || profile.AccountID != accountID {
		return ErrSourceProfileInvalid
	}
	if err := p.addPin(filepath.Join(base, "access", "secret.key"), true, 128); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.NewSectionReader(p.pins[len(p.pins)-1].file, 0, 129))
	if err != nil {
		return ErrSourceProfileInvalid
	}
	p.cipher, err = secrets.DecodeKey(string(raw))
	clear(raw)
	if err != nil {
		return ErrSourceProfileInvalid
	}
	for _, db := range []string{filepath.Join(base, "state", "core.sqlite3"), filepath.Join(base, "integrations", "integrations.sqlite3")} {
		if err := p.addPin(db, false, 0); err != nil {
			return err
		}
	}
	return p.CheckStaging(ctx)
}

func (p *SourceImportProfile) checkPins(ctx context.Context) error {
	if _, err := privatefile.CheckRoot(p.root); err != nil {
		return ErrSourceProfileInvalid
	}
	if _, err := os.Lstat(filepath.Join(p.root, ".storage-paused")); !os.IsNotExist(err) {
		return ErrSourceProfileInvalid
	}
	for _, pin := range p.pins {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := os.Lstat(pin.path)
		if err != nil || current.Mode() != pin.info.Mode() || !os.SameFile(current, pin.info) {
			return ErrSourceProfileInvalid
		}
		held, err := pin.file.Stat()
		if err != nil || held.Mode() != pin.info.Mode() || !os.SameFile(held, current) || (!held.IsDir() && !sourceProfileSingleFile(held)) {
			return ErrSourceProfileInvalid
		}
		if pin.immutable {
			if current.Size() != pin.info.Size() || !current.ModTime().Equal(pin.info.ModTime()) {
				return ErrSourceProfileInvalid
			}
			data, err := io.ReadAll(io.NewSectionReader(pin.file, 0, pin.info.Size()+1))
			if err != nil || sha256.Sum256(data) != pin.digest {
				return ErrSourceProfileInvalid
			}
		}
		if filepath.Ext(pin.path) == ".sqlite3" {
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				info, err := os.Lstat(pin.path + suffix)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil || !sourceProfileSingleFile(info) || info.Mode().Perm()&0077 != 0 {
					return ErrSourceProfileInvalid
				}
			}
		}
	}
	return nil
}

func sourceProfileSingleFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && ok && stat.Nlink == 1
}
