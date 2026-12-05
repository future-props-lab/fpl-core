package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/bridges"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type bridgeModel struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Enabled      bool     `json:"enabled"`
	Capabilities []string `json:"capabilities"`
}
type bridgeProvider struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Models []bridgeModel `json:"models"`
}
type bridgeSession struct {
	identity     identity.Bridge
	tenant       *tenants.Tenant
	mu           sync.Mutex
	applications map[string]bridges.Registration
	models       []bridgeProvider
}
type bridgeAPI struct {
	business Business
	hub      *bridges.Hub
	mu       sync.Mutex
	sessions map[string]*bridgeSession
}

func (b Business) installBridges(mux *http.ServeMux, hub *bridges.Hub) {
	api := &bridgeAPI{business: b, hub: hub, sessions: map[string]*bridgeSession{}}
	mux.HandleFunc("POST /v1/bridges", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := b.Identity.Current(r, false)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Name string `json:"name"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		paired, err := b.Identity.Store.PairBridge(r.Context(), s, body.Name)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, paired)
		return nil
	}))
	mux.HandleFunc("GET /v1/bridges", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := b.Identity.Current(r, false)
		if err != nil {
			return err
		}
		rows, err := b.Identity.Store.Bridges(r.Context(), s.AccountID)
		if err != nil {
			return err
		}
		items := []any{}
		for _, row := range rows {
			var app any
			if row.ApplicationID != "" {
				app = row.ApplicationID
			}
			items = append(items, map[string]any{"id": row.ID, "name": row.Name, "kind": "dsh", "application_id": app, "connected": hub.Connected(row.ID)})
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("DELETE /v1/bridges/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := b.Identity.Current(r, false)
		if err != nil {
			return err
		}
		id := r.PathValue("id")
		if err := b.Identity.Store.RevokeBridge(r.Context(), s.AccountID, id); err != nil {
			return err
		}
		hub.Disconnect(id)
		jsonio.Write(w, 200, map[string]any{"revoked": true})
		return nil
	}))
	mux.HandleFunc("GET /v1/applications", handle(api.applications))
	mux.HandleFunc("GET /v1/bridge", handle(func(w http.ResponseWriter, r *http.Request) error {
		// Browser sessions and application/management tokens cannot authenticate
		// this endpoint. The outer boundary checks Host and same-origin rules.
		if r.Header.Get("Cookie") != "" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != b.Identity.Origin) {
			return fault.New(403, "invalid_origin", "连接来源无效")
		}
		authorization := strings.Fields(r.Header.Get("Authorization"))
		if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") {
			return fault.New(401, "unauthorized", "需要连接配对凭据")
		}
		value := authorization[1]
		paired, err := b.Identity.Store.AuthenticateBridge(r.Context(), value)
		if err != nil {
			return err
		}
		account, err := b.Identity.Store.Account(r.Context(), paired.AccountID)
		if err != nil {
			return err
		}
		tenant, err := b.Tenants.Open(r.Context(), account)
		if err != nil {
			return err
		}
		session := &bridgeSession{identity: paired, tenant: tenant, applications: map[string]bridges.Registration{}, models: []bridgeProvider{}}
		defer func() {
			api.mu.Lock()
			if api.sessions[paired.ID] == session {
				delete(api.sessions, paired.ID)
			}
			api.mu.Unlock()
		}()
		hub.Serve(w, r, paired.ID, func(ctx context.Context) error { _, err := b.Identity.Store.AuthenticateBridge(ctx, value); return err }, func(_ *bridges.Connection) bridges.Handler {
			api.mu.Lock()
			api.sessions[paired.ID] = session
			api.mu.Unlock()
			return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
				// Also check inside the worker; a revoked request waiting behind a
				// concurrent registration must not use the handshake's old identity.
				if _, err := b.Identity.Store.AuthenticateBridge(ctx, value); err != nil {
					return nil, err
				}
				return api.invoke(ctx, session, method, params)
			}
		})
		return nil
	}))
}

func (api *bridgeAPI) applications(w http.ResponseWriter, r *http.Request) error {
	s, err := api.business.Identity.Current(r, false)
	if err != nil {
		return err
	}
	a, err := api.business.Identity.Store.Account(r.Context(), s.AccountID)
	if err != nil {
		return err
	}
	t, err := api.business.Tenants.Open(r.Context(), a)
	if err != nil {
		return err
	}
	pairs, err := api.business.Identity.Store.Bridges(r.Context(), s.AccountID)
	if err != nil {
		return err
	}
	saved, _, err := bridges.ReadCatalog(r.Context(), t.Store)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for _, pair := range pairs {
		api.mu.Lock()
		session := api.sessions[pair.ID]
		api.mu.Unlock()
		for id, entry := range saved[pair.ID] {
			status := "offline"
			if session != nil {
				session.mu.Lock()
				_, registered := session.applications[id]
				session.mu.Unlock()
				if !registered {
					continue
				}
				status = "ready"
				if entry.URL == "" {
					status = "no_entry"
				}
			}
			raw, _ := json.Marshal(entry)
			var row map[string]any
			_ = json.Unmarshal(raw, &row)
			row["id"] = bridges.Scope(pair.ID, id)
			row["application_id"] = id
			row["bridge_id"] = pair.ID
			row["bridge_name"] = pair.Name
			row["status"] = status
			items = append(items, row)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a["name"] == b["name"] {
			return a["id"].(string) < b["id"].(string)
		}
		return a["name"].(string) < b["name"].(string)
	})
	jsonio.Write(w, 200, map[string]any{"items": items})
	return nil
}
