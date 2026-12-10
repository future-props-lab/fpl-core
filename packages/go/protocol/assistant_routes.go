package protocol

// AssistantRoutes is the finite browser contract shared by standalone Core
// and application hosts. No arbitrary Core path or identity can be forwarded.
func AssistantRoutes() []struct {
	Pattern, Method string
	Body            bool
} {
	return []struct {
		Pattern, Method string
		Body            bool
	}{
		{"GET /v1/amadeus/source-history", "assistant.source-history", false},
		{"GET /v1/amadeus/conversations", "assistant.conversations", false},
		{"POST /v1/amadeus/conversations", "assistant.create", false},
		{"GET /v1/amadeus/runs/active", "assistant.active", false},
		{"GET /v1/amadeus/conversations/{conversation_id}", "assistant.detail", false},
		{"PATCH /v1/amadeus/conversations/{conversation_id}", "assistant.patch", true},
		{"DELETE /v1/amadeus/conversations/{conversation_id}", "assistant.delete", false},
		{"GET /v1/amadeus/conversations/{conversation_id}/files", "assistant.file-list", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/skills/{skill_id}/load", "assistant.skill-load", false},
		{"GET /v1/amadeus/conversations/{conversation_id}/skills/{skill_id}/{version}/files/{relative_path...}", "assistant.skill-file", false},
		{"PUT /v1/amadeus/conversations/{conversation_id}/files/{kind}/{name}", "assistant.file-write", true},
		{"GET /v1/amadeus/conversations/{conversation_id}/runs", "assistant.history", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs", "assistant.start", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/cancel", "assistant.cancel", false},
		{"GET /v1/amadeus/conversations/{conversation_id}/runs/{run_id}", "assistant.run", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/instructions", "assistant.instruction", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/messages", "assistant.message", true},
		{"PUT /v1/amadeus/conversations/{conversation_id}/messages/{message_id}/pin", "assistant.pin", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/messages/{message_id}/fork", "assistant.fork", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/actions", "assistant.propose", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/actions/{action_id}/decision", "assistant.decide", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/actions/{action_id}/execute", "assistant.execute", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/actions/{action_id}/cancel", "assistant.action-cancel", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/questions/{question_id}/answer", "assistant.answer", true},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/pause-approval", "assistant.server-owned", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/question", "assistant.server-owned", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/events", "assistant.server-owned", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/heartbeat", "assistant.server-owned", false},
		{"POST /v1/amadeus/conversations/{conversation_id}/runs/{run_id}/finish", "assistant.server-owned", false},
		{"POST /v1/amadeus/model-turn", "assistant.model-turn", false},
	}
}
func AssistantRead(method string) bool {
	switch method {
	case "assistant.source-history", "assistant.conversations", "assistant.detail", "assistant.active", "assistant.history", "assistant.run", "assistant.file-list", "assistant.file-stat", "assistant.skill-file":
		return true
	}
	return false
}
