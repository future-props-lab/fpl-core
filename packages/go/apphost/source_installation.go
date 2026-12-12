package apphost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// PublishedInstallation is a read-only handover witness for this host's own
// coordinator metadata. It opens no business database or original file, issues
// no execution permit and cannot bypass a paused/unpublished installation.
type PublishedInstallation struct {
	publishedInstallationPrivacy
	mu                sync.Mutex
	root, application string
	core              *client.Client
	identitySHA       [32]byte
	proof             protocol.SourcePublication
	closed            bool
}

// Promote redaction to both values and pointers without copying live state.
type publishedInstallationPrivacy struct{}

func (publishedInstallationPrivacy) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private published source installation]")
}
func (publishedInstallationPrivacy) MarshalJSON() ([]byte, error) { return nil, ErrPausedInstallation }

func OpenPublishedInstallation(ctx context.Context, root, application string) (out *PublishedInstallation, resultErr error) {
	if _, err := (Definition{ApplicationID: application}).owned(root); err != nil {
		return nil, err
	}
	config, err := readIdentity(filepath.Join(root, "identity.json"), application)
	if err != nil {
		return nil, err
	}
	raw, err := privatefile.Read(filepath.Join(root, "identity.json"), 16<<10)
	if err != nil {
		return nil, err
	}
	var held IdentityConfig
	if json.Unmarshal(raw, &held) != nil || len(config.OwnerAliases) != 0 {
		return nil, ErrPausedInstallation
	}
	want, _ := json.Marshal(config)
	got, _ := json.Marshal(held)
	if !bytes.Equal(want, got) {
		return nil, ErrPausedInstallation
	}
	core, err := client.New(config.Origin, config.ID, config.Token)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			core.CloseIdleConnections()
		}
	}()
	if err = checkSourcePublication(ctx, root, core); err != nil {
		return nil, err
	}
	publication, err := privatefile.Read(filepath.Join(root, sourcePublicationName), 16<<10)
	if err != nil {
		return nil, err
	}
	var proof protocol.SourcePublication
	if json.Unmarshal(publication, &proof) != nil || proof.State != "published" || proof.ApplicationID != application || proof.AccountID == "" {
		return nil, ErrPausedInstallation
	}
	out = &PublishedInstallation{root: root, application: application, core: core, identitySHA: sha256.Sum256(raw), proof: proof}
	if err = out.Check(ctx); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *PublishedInstallation) Publication() protocol.SourcePublication {
	if s == nil {
		return protocol.SourcePublication{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return protocol.SourcePublication{}
	}
	return s.proof
}
func (s *PublishedInstallation) Check(ctx context.Context) error {
	if s == nil {
		return ErrPausedInstallation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrPausedInstallation
	}
	if _, err := (Definition{ApplicationID: s.application}).owned(s.root); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(s.root, "identity.json"), 16<<10)
	if err != nil || sha256.Sum256(raw) != s.identitySHA {
		return ErrPausedInstallation
	}
	if err = checkSourcePublication(ctx, s.root, s.core); err != nil {
		return err
	}
	raw, err = privatefile.Read(filepath.Join(s.root, sourcePublicationName), 16<<10)
	var current protocol.SourcePublication
	if err != nil || json.Unmarshal(raw, &current) != nil || current != s.proof {
		return ErrPausedInstallation
	}
	return ctx.Err()
}
func (s *PublishedInstallation) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.core.CloseIdleConnections()
		s.closed = true
	}
}
