package videoprovider

import "encoding/json"

// RestorePrepared validates a previously persisted normalized snapshot. It does
// not establish ownership or authorize submission: the task owner must bind the
// snapshot to its input, connection, credential grant and durable issue attempt.
// No seed/client ID is ever generated during restoration.
func RestorePrepared(raw []byte) (Prepared, error) {
	m, e := decodeObject(raw, 2<<20)
	if e != nil {
		return Prepared{}, e
	}
	if len(m) < 4 || len(m) > 5 || m["version"] != json.Number("1") {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	for k := range m {
		if !contains(k, "version", "kind", "model", "client_id", "payload") {
			return Prepared{}, fault("invalid_prepared_snapshot", false, false)
		}
	}
	kind, ok := m["kind"].(string)
	if !ok {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	model, ok := m["model"].(string)
	if !ok {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	id, ok := str(m, "client_id", "")
	if !ok {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	payload, ok := m["payload"].(map[string]any)
	if !ok {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	body, e := json.Marshal(payload)
	if e != nil || len(body) > 1<<20 {
		return Prepared{}, fault("invalid_prepared_snapshot", false, false)
	}
	// Version 1 already contains the prepared workflow, including legacy numeric
	// spellings. Restoring it must not reinterpret a frozen request through the
	// newer DTO coercion layer or change an already issued request.
	return prepareWorkflow(kind, model, payload, Defaults{ClientID: id})
}
