package apphost

import (
	"context"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// RefreshBrowserWrite verifies the original browser session and audience, rather
// than inferring browser provenance from a cookie or an administrator role.
// It also rechecks explicit owner aliases. Call again inside the write boundary.
func (p Principal) RefreshBrowserWrite(ctx context.Context) error {
	if !slices.Contains(p.Actor.Scopes, "studio:write") {
		return fault.New(403, "browser_session_required", "此操作需要当前账号的浏览器会话")
	}
	return p.refreshBrowserSession(ctx)
}

func (p Principal) refreshBrowserSession(ctx context.Context) error {
	if p.authority == nil || p.plugin != nil || p.peer != nil || p.Actor.AuthKind != "session" || p.Actor.Purpose != "studio" || p.Actor.SessionID == nil || *p.Actor.SessionID == "" || p.Actor.UserID != p.Account.ID || p.Actor.PlatformRole != p.Account.Role || !slices.Contains(p.Actor.Scopes, "studio:private_read") {
		return fault.New(403, "browser_session_required", "此操作需要当前账号的浏览器会话")
	}
	_, err := checkBackgroundSession(ctx, p.authority, p.Token, backgroundBinding{
		Version: 1, Application: p.authority.ApplicationID(), Kind: "browser",
		Identity: JobAuthorization{AccountID: p.Account.ID, OwnerID: p.OwnerID, Role: p.Account.Role, SessionID: *p.Actor.SessionID},
	})
	return err
}
