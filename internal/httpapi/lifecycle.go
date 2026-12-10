package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
)

func (b Business) installLifecycle(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/applications/{application}/lifecycle", handle(func(w http.ResponseWriter, r *http.Request) error {
		application := r.PathValue("application")
		if err := b.Identity.applicationCredential(r, application); err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Action    string `json:"action"`
			Operation string `json:"operation"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		if (body.Action != "stop" && body.Action != "resume") || len(body.Operation) < 1 || len(body.Operation) > 100 {
			return fault.New(422, "validation", "生命周期请求无效")
		}
		result := protocol.LifecycleReceipt{Blocked: []protocol.LifecycleBlocker{}, Paused: body.Action == "stop", Operation: body.Operation}
		accounts, err := b.Identity.Store.Accounts(r.Context())
		if err != nil {
			return err
		}
		if b.SourceVisual != nil {
			accounts, err = b.SourceVisual.LifecycleAccounts(r.Context(), application, accounts)
			if err != nil {
				return err
			}
		}
		// The application may fence only its own tasks, across every Core account.
		// Do not use recent history pagination or drop disabled-account uncertainty.
		for _, account := range accounts {
			if !account.Active {
				result.Blocked = append(result.Blocked, protocol.LifecycleBlocker{Kind: "inactive_account_requires_review", ID: account.ID})
				continue
			}
			tenant, err := b.Tenants.Open(r.Context(), account)
			if err != nil {
				return err
			}
			receipt, err := tenant.Execution.Coordinate(r.Context(), application, body.Action, body.Operation)
			if err != nil {
				return err
			}
			for _, blocked := range receipt.Blocked {
				result.Blocked = append(result.Blocked, protocol.LifecycleBlocker{Kind: blocked.Kind, ID: blocked.ID})
			}
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
