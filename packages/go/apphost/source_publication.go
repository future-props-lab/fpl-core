package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const sourcePublicationName = "source-publication.json"

func sourcePublicationProof(ctx context.Context, root string, core *client.Client, wantSHA string) (protocol.SourcePublication, error) {
	return sourcePublicationProofFor(ctx, root, core, wantSHA, "dsh-visual-workshop", "visual")
}
func sourcePublicationProofFor(ctx context.Context, root string, core *client.Client, wantSHA, application, scope string) (protocol.SourcePublication, error) {
	var empty protocol.SourcePublication
	owner, err := (Definition{ApplicationID: application}).ownedForMaintenance(root)
	if err != nil {
		return empty, err
	}
	binding, err := readInstallation(root)
	if err != nil {
		return empty, err
	}
	raw, err := privatefile.Read(filepath.Join(root, "desktop-entry.json"), 16<<10)
	if err != nil {
		return empty, ErrPausedInstallation
	}
	var desktop desktopEntryRecord
	if json.Unmarshal(raw, &desktop) != nil || desktop.Schema != 1 || desktop.Instance != owner.Instance || desktop.Application != binding.ApplicationID || desktop.Account != binding.AccountID || desktop.CoreOrigin != binding.CoreOrigin || desktop.Origin != binding.ApplicationOrigin {
		return empty, ErrPausedInstallation
	}
	out, err := core.SourcePublication(ctx, desktop.BridgeToken, wantSHA)
	if err != nil {
		return empty, err
	}
	if out.Version != 1 || out.Scope != scope || out.State != "published" || out.ApplicationID != binding.ApplicationID || out.ApplicationInstance != owner.Instance || out.AccountID != binding.AccountID || out.CoreOrigin != binding.CoreOrigin || out.ApplicationOrigin != binding.ApplicationOrigin || out.ProviderSHA256 != wantSHA {
		return empty, ErrPausedInstallation
	}
	now, err := privatefile.Read(filepath.Join(root, "desktop-entry.json"), 16<<10)
	if err != nil || string(now) != string(raw) {
		return empty, ErrPausedInstallation
	}
	return out, nil
}

// ActivateSourceVisual releases only this provider's staging pause after its
// own stopped verification and fresh Core installation/publication proof. The
// old marker is retained as evidence. No user pairing or session is performed.
func ActivateSourceVisual(ctx context.Context, root, providerSHA string, verify func(context.Context, PausedInstallation) error) error {
	return activateSourceApplication(ctx, root, providerSHA, "dsh-visual-workshop", "visual", "visual-source-publication.json", verify)
}
func ActivateSourceApplication(ctx context.Context, root, application, providerSHA string, verify func(context.Context, PausedInstallation) error) error {
	scope := sourceScopeFor(application)
	if scope == "" || scope == "visual" {
		return ErrPausedInstallation
	}
	return activateSourceApplication(ctx, root, providerSHA, application, scope, "application-source-publication.json", verify)
}
func sourceScopeFor(application string) string {
	switch application {
	case "dsh-visual-workshop":
		return "visual"
	case "dsh-video-editor":
		return "video"
	case "dsh-presentation-workshop":
		return "presentation"
	case "dsh-thought-workshop":
		return "thought"
	}
	return ""
}
func activateSourceApplication(ctx context.Context, root, providerSHA, application, scope, providerFile string, verify func(context.Context, PausedInstallation) error) error {
	return withPausedInstallation(ctx, root, application, func(p PausedInstallation) error {
		if verify == nil {
			return ErrPausedInstallation
		}
		return verify(ctx, p)
	}, func(p PausedInstallation) error {
		raw, err := privatefile.Read(filepath.Join(root, providerFile), 64<<20)
		if err != nil {
			return err
		}
		h := sha256.Sum256(raw)
		if hex.EncodeToString(h[:]) != providerSHA {
			return ErrPausedInstallation
		}
		config, err := readIdentity(filepath.Join(root, "identity.json"), p.ApplicationID)
		if err != nil {
			return err
		}
		core, err := client.New(config.Origin, config.ID, config.Token)
		if err != nil {
			return err
		}
		defer core.CloseIdleConnections()
		proof, err := sourcePublicationProofFor(ctx, root, core, providerSHA, application, scope)
		if err != nil {
			return err
		}
		if err = p.Check(ctx); err != nil {
			return err
		}
		path := filepath.Join(root, sourcePublicationName)
		if existing, e := privatefile.Read(path, 16<<10); e == nil {
			var prior protocol.SourcePublication
			if json.Unmarshal(existing, &prior) != nil || prior != proof {
				return ErrPausedInstallation
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		if err = privatefile.JSON(path, proof); err != nil {
			return err
		}
		retained := filepath.Join(root, ".source-import-pause")
		if _, err = os.Lstat(retained); !os.IsNotExist(err) {
			return ErrPausedInstallation
		}
		if err = p.Check(ctx); err != nil {
			return err
		}
		if err = os.Rename(filepath.Join(root, ".storage-paused"), retained); err != nil {
			return err
		}
		dir, err := os.Open(root)
		if err != nil {
			return err
		}
		defer dir.Close()
		return dir.Sync()
	})
}

// Startup checks the completed scope before provider stores or workers open.
func checkSourcePublication(ctx context.Context, root string, core *client.Client) error {
	application := core.ApplicationID()
	scope := sourceScopeFor(application)
	file := "application-source-publication.json"
	if scope == "visual" {
		file = "visual-source-publication.json"
	}
	raw, err := privatefile.Read(filepath.Join(root, file), 64<<20)
	if os.IsNotExist(err) {
		if _, e := os.Lstat(filepath.Join(root, ".source-import-pause")); !os.IsNotExist(e) {
			return ErrPausedInstallation
		}
		return nil
	}
	if err != nil {
		return err
	}
	h := sha256.Sum256(raw)
	proof, err := sourcePublicationProofFor(ctx, root, core, hex.EncodeToString(h[:]), application, scope)
	if err != nil {
		return err
	}
	raw, err = privatefile.Read(filepath.Join(root, sourcePublicationName), 16<<10)
	var expected protocol.SourcePublication
	if err != nil || json.Unmarshal(raw, &expected) != nil || expected != proof {
		return ErrPausedInstallation
	}
	return nil
}
