package protocol

import (
	"net/netip"
	"regexp"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Actor is the application-to-application identity vocabulary owned by Core.
// Optional pointers preserve the existing JSON null fields used by Python clients.
type Actor struct {
	UserID              string   `json:"user_id"`
	PlatformRole        string   `json:"platform_role"`
	AuthKind            string   `json:"auth_kind"`
	Scopes              []string `json:"scopes"`
	SessionID           *string  `json:"session_id"`
	APIKeyID            *string  `json:"api_key_id"`
	Local               bool     `json:"local"`
	ReauthenticatedAt   *string  `json:"reauthenticated_at"`
	Purpose             string   `json:"purpose"`
	APIKeyName          *string  `json:"api_key_name"`
	APIKeyPrefix        *string  `json:"api_key_prefix"`
	ClientIP            *string  `json:"client_ip"`
	DesktopTicketSHA256 *string  `json:"desktop_ticket_sha256"`
}

var checksumPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *Actor) Validate() error {
	bad := func() error { return fault.New(422, "validation", "应用身份上下文无效") }
	if a.UserID == "" || len(a.UserID) > 100 || (a.PlatformRole != "admin" && a.PlatformRole != "user") {
		return bad()
	}
	if a.Purpose == "" {
		a.Purpose = "studio"
	}
	if a.Purpose != "studio" && a.Purpose != "management" {
		return bad()
	}
	if len(a.Scopes) > 1000 {
		return bad()
	}
	for _, scope := range a.Scopes {
		if scope == "" || len(scope) > 160 {
			return bad()
		}
	}
	if a.AuthKind == "session" {
		if a.SessionID == nil || *a.SessionID == "" || a.APIKeyID != nil || a.APIKeyName != nil || a.APIKeyPrefix != nil {
			return bad()
		}
	} else if a.AuthKind == "management_api_key" {
		if a.APIKeyID == nil || *a.APIKeyID == "" || a.SessionID != nil || a.Local {
			return bad()
		}
	} else {
		return bad()
	}
	if a.ClientIP != nil {
		if len(*a.ClientIP) > 64 {
			return bad()
		}
		if _, err := netip.ParseAddr(*a.ClientIP); err != nil {
			return bad()
		}
	}
	if a.ReauthenticatedAt != nil {
		if _, err := time.Parse(time.RFC3339Nano, *a.ReauthenticatedAt); err != nil {
			return bad()
		}
	}
	if a.APIKeyName != nil && len(*a.APIKeyName) > 64 {
		return bad()
	}
	if a.APIKeyPrefix != nil && len(*a.APIKeyPrefix) > 16 {
		return bad()
	}
	if a.DesktopTicketSHA256 != nil && (a.AuthKind != "session" || a.Purpose != "studio" || a.PlatformRole != "admin" || !checksumPattern.MatchString(*a.DesktopTicketSHA256)) {
		return bad()
	}
	return nil
}
