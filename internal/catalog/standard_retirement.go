package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ArchiveStandardRetirement runs before queue recovery. It preserves the exact
// original configuration bytes in the owning account, including unknown fields.
// Credentials, model files and issued task snapshots are never removed.
func (c Catalog) ArchiveStandardRetirement(ctx context.Context) error {
	catalog, err := c.Store.Config(ctx, "catalog", json.RawMessage(`{"providers":[]}`))
	if err != nil {
		return err
	}
	connections, err := c.Store.Config(ctx, "connections", json.RawMessage(`[]`))
	if err != nil {
		return err
	}
	defaults, err := c.Store.Config(ctx, "defaults", json.RawMessage(`{}`))
	if err != nil {
		return err
	}
	var routes []Connection
	var selected map[string]Selection
	var document Document
	if err = json.Unmarshal(connections.Value, &routes); err != nil {
		return err
	}
	if err = json.Unmarshal(defaults.Value, &selected); err != nil {
		return err
	}
	if err = json.Unmarshal(catalog.Value, &document); err != nil {
		return err
	}
	retired := map[string]bool{}
	for _, p := range document.Providers {
		if RetiredKind(p.Kind) {
			retired[p.ID] = true
		}
	}
	active := []Connection{}
	changed := false
	for _, route := range routes {
		if RetiredKind(route.Kind) {
			retired[route.ID] = true
			changed = true
		} else {
			active = append(active, route)
		}
	}
	for purpose, selection := range selected {
		if retired[selection.ConnectionID] || selection.Kind == "local" || purpose == "voice" {
			delete(selected, purpose)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	snapshot, err := json.Marshal(map[string]any{"version": 1, "catalog": catalog, "connections": connections, "defaults": defaults})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(snapshot)
	key := "_standard_retired_v1:" + hex.EncodeToString(digest[:])
	updates := map[string]json.RawMessage{key: snapshot}
	updates["connections"], err = json.Marshal(active)
	if err != nil {
		return err
	}
	updates["defaults"], err = json.Marshal(selected)
	if err != nil {
		return err
	}
	return c.Store.SaveConfigs(ctx, "catalog", catalog.Revision, updates)
}
