package protocol

import "strings"

const AssistantProjectPurpose = "assistant.project.read"
const AssistantProjectPath = "/_internal/v1/amadeus/project-access/"

// Project keys are path segments, never caller-selected URLs or routes.
func AssistantProjectKey(resource, id string) bool {
	return resource != "" && len(resource) <= 40 && id != "" && id != "." && id != ".." && len(id) <= 1024 && !strings.ContainsAny(resource+id, "/\\%?#\x00\r\n")
}
