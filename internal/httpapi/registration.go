package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func integerField(raw json.RawMessage, fallback, min, max int64) (int64, error) {
	if len(raw) == 0 {
		return fallback, nil
	}
	var value jsonio.Integer64
	if json.Unmarshal(raw, &value) != nil || int64(value) < min || int64(value) > max {
		return 0, fault.New(422, "validation", "整数字段无效")
	}
	return int64(value), nil
}
func queryPage(r *http.Request) (int, int, error) {
	values := []int{1, 25}
	for index, key := range []string{"page", "page_size"} {
		if r.URL.Query().Has(key) {
			v, err := strconv.Atoi(r.URL.Query().Get(key))
			if err != nil || v < 1 || (index == 1 && v > 100) {
				return 0, 0, fault.New(422, "validation", "分页参数无效")
			}
			values[index] = v
		}
	}
	return values[0], values[1], nil
}

func authMe(account identity.Account, expires int64) any {
	var avatar *string
	if account.AvatarPath != "" {
		value := "/v1/account/profile/avatar"
		avatar = &value
	}
	return struct {
		StorageUpgrade bool     `json:"storage_upgrade_required"`
		User           any      `json:"user"`
		Permissions    []string `json:"permission_keys"`
		ChangePassword bool     `json:"must_change_password"`
		Expires        string   `json:"session_expires_at"`
	}{User: struct {
		ID       string  `json:"id"`
		Username string  `json:"username"`
		Name     string  `json:"display_name"`
		Email    *string `json:"email"`
		Avatar   *string `json:"avatar_url"`
		Admin    bool    `json:"is_platform_admin"`
		Role     string  `json:"platform_role"`
		Revision int64   `json:"revision"`
	}{account.ID, account.Username, account.DisplayName, account.Email, avatar, account.Role == "admin", account.Role, account.Revision}, Permissions: permissions(account.Role), ChangePassword: account.MustChangePassword, Expires: time.Unix(expires, 0).UTC().Format(time.RFC3339)}
}

func (i Identity) installInvitations(mux *http.ServeMux) {
	const base = "/v1/platform/registration-invite-codes"
	mux.HandleFunc("POST /v1/auth/register", handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := i.browser(r); err != nil {
			return err
		}
		body, err := jsonio.Decode[identity.AccountRegistration](w, r, 16<<10)
		if err != nil {
			return err
		}
		credentials, err := i.Store.RedeemInvitation(r.Context(), body, requestIP(r), i.PrepareAccount)
		if err != nil {
			return err
		}
		cookies(w, credentials)
		session, err := i.Store.Session(r.Context(), credentials.Token, "core")
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 201, authMe(credentials.Account, session.Expires))
		return nil
	}))
	for _, route := range []struct{ method, suffix, action string }{
		{"GET", "", "list"}, {"POST", "", "create"}, {"PATCH", "/{invite_id}", "patch"}, {"POST", "/{invite_id}/actions", "action"}, {"POST", "/{invite_id}/secret", "secret"}, {"GET", "/{invite_id}/redemptions", "redemptions"},
	} {
		mux.HandleFunc(route.method+" "+base+route.suffix, handle(func(w http.ResponseWriter, r *http.Request) error {
			session, err := i.Current(r, true)
			if err != nil {
				return err
			}
			if i.Invitations == nil {
				return fault.New(503, "credentials_unavailable", "邀请码组件不可用")
			}
			w.Header().Set("Cache-Control", "no-store")
			id := r.PathValue("invite_id")
			switch route.action {
			case "list", "redemptions":
				page, size, err := queryPage(r)
				if err != nil {
					return err
				}
				if route.action == "list" {
					result, err := i.Invitations.List(r.Context(), session, r.URL.Query().Get("q"), r.URL.Query().Get("status"), page, size)
					if err != nil {
						return err
					}
					jsonio.Write(w, 200, result)
				} else {
					result, err := i.Invitations.Redemptions(r.Context(), session, id, page, size)
					if err != nil {
						return err
					}
					jsonio.Write(w, 200, result)
				}
			case "create":
				body, err := jsonio.Decode[struct {
					Name    string          `json:"name"`
					MaxUses json.RawMessage `json:"max_uses"`
					Days    json.RawMessage `json:"validity_days"`
				}](w, r, 16<<10)
				if err != nil {
					return err
				}
				maxUses, err := integerField(body.MaxUses, 1, 1, 10000)
				if err != nil {
					return err
				}
				days, err := integerField(body.Days, 7, 1, 365)
				if err != nil {
					return err
				}
				invite, secret, err := i.Invitations.Create(r.Context(), session, body.Name, int(maxUses), int(days), requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 201, map[string]any{"invite": invite, "secret": secret})
			case "secret":
				secret, err := i.Invitations.Reveal(r.Context(), session, id, requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, map[string]string{"secret": secret})
			case "patch":
				body, err := jsonio.Decode[struct {
					Expected *jsonio.Integer64 `json:"expected_revision"`
					Enabled  *bool             `json:"enabled"`
					MaxUses  *jsonio.Integer64 `json:"max_uses"`
				}](w, r, 16<<10)
				if err != nil {
					return err
				}
				if body.Expected == nil {
					return fault.New(422, "validation", "需要邀请码修订版本")
				}
				change := identity.InvitationChange{Expected: int64(*body.Expected), Action: "updated", Enabled: body.Enabled}
				if body.MaxUses != nil {
					if *body.MaxUses < 1 || *body.MaxUses > 10000 {
						return fault.New(422, "validation", "邀请码配额无效")
					}
					n := int(*body.MaxUses)
					change.MaxUses = &n
				}
				invite, err := i.Invitations.Change(r.Context(), session, id, change, requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, invite)
			case "action":
				body, err := jsonio.Decode[struct {
					Expected *jsonio.Integer64 `json:"expected_revision"`
					Action   string            `json:"action"`
					Days     json.RawMessage   `json:"days"`
				}](w, r, 16<<10)
				if err != nil {
					return err
				}
				if body.Expected == nil || (body.Action != "extend" && body.Action != "reset_expiry" && body.Action != "delete") {
					return fault.New(422, "validation", "邀请码操作或修订版本无效")
				}
				days, err := integerField(body.Days, 7, 1, 365)
				if err != nil {
					return err
				}
				invite, err := i.Invitations.Change(r.Context(), session, id, identity.InvitationChange{Expected: int64(*body.Expected), Action: body.Action, Days: int(days)}, requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, invite)
			}
			return nil
		}))
	}
}
