package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// PublishedOriginalSource uses the existing machine installation's public
// desktop/session and original SDK. It is not a raw vault or SQLite reader.
type PublishedOriginalSource struct {
	installation *PublishedInstallation
	session      string
}

func (PublishedOriginalSource) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private published original source]")
}
func (PublishedOriginalSource) MarshalJSON() ([]byte, error) { return nil, ErrPausedInstallation }
func (s *PublishedInstallation) OriginalSource(ctx context.Context) (*PublishedOriginalSource, error) {
	if e := s.Check(ctx); e != nil {
		return nil, e
	}
	raw, e := privatefile.Read(filepath.Join(s.root, "desktop-entry.json"), 16<<10)
	if e != nil {
		return nil, e
	}
	var entry desktopEntryRecord
	if json.Unmarshal(raw, &entry) != nil || entry.Application != s.application || entry.Account != s.proof.AccountID {
		return nil, ErrPausedInstallation
	}
	credentials, e := s.core.LocalDesktopSession(ctx, entry.BridgeToken)
	if e != nil {
		return nil, e
	}
	if credentials.Account.ID != s.proof.AccountID || credentials.Token == "" {
		return nil, ErrPausedInstallation
	}
	if e = s.Check(ctx); e != nil {
		return nil, e
	}
	return &PublishedOriginalSource{s, credentials.Token}, nil
}
func (s *PublishedOriginalSource) Metadata(ctx context.Context, id string) (protocol.SourceOriginal, error) {
	if s == nil || s.installation == nil {
		return protocol.SourceOriginal{}, ErrPausedInstallation
	}
	m, e := s.installation.core.SourceOriginal(ctx, s.session, id, 64<<30)
	if e != nil {
		return m, e
	}
	return m, nil
}
func (s *PublishedOriginalSource) Copy(ctx context.Context, m protocol.SourceOriginal, out io.Writer) error {
	if s == nil || s.installation == nil {
		return ErrPausedInstallation
	}
	if e := s.installation.core.CopySourceOriginal(ctx, s.session, m, 64<<30, out); e != nil {
		return e
	}
	return nil
}

// The SDK still checks fresh source user/account/application authority before
// and after each stream. The surrounding batch separately rechecks the whole
// Host publication before publishing its independent index.
func (s *PublishedOriginalSource) CopySelected(ctx context.Context, id, sha string, bytes int64, out io.Writer) (protocol.SourceOriginal, error) {
	if s == nil || s.installation == nil {
		return protocol.SourceOriginal{}, ErrPausedInstallation
	}
	return s.installation.core.CopySelectedSourceOriginal(ctx, s.session, id, sha, bytes, 64<<30, out)
}
