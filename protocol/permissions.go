package protocol

import "slices"

func PermissionKeys(role string) []string {
	if role != "admin" && role != "user" {
		return []string{}
	}
	values := []string{"content.read", "logs.read", "audit.read", "docs.developer", "content.write", "models.use", "configuration.manage", "diagnostics.model", "diagnostics.realtime", "tools.sensitive"}
	if role == "admin" {
		values = append(values, "projects.certify", "cloud-control.access")
	}
	slices.Sort(values)
	return values
}
