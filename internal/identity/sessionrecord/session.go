// Package sessionrecord contains the account session projection shared by storage adapters.
package sessionrecord

type Session struct {
	Kind               string `json:"kind"`
	AccountID          string `json:"account_id"`
	CSRF               string `json:"csrf"`
	Expires            int64  `json:"expires"`
	Audience           string `json:"audience"`
	Role               string `json:"role"`
	Revision           int64  `json:"revision"`
	MustChangePassword bool   `json:"must_change_password"`
	Digest             string `json:"-"`
}
