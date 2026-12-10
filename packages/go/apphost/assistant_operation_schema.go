package apphost

// Structural arguments are generated from the exact provider declaration.
// Business value constraints remain with the registered GET handler.
func readOperationSchema(op ReadOperation) map[string]any {
	paths := map[string]any{}
	requiredPaths := []string{}
	for _, match := range operationParameter.FindAllStringSubmatch(op.Path, -1) {
		paths[match[1]] = map[string]any{"type": "string", "minLength": 1, "not": map[string]any{"enum": []string{".", ".."}}, "pattern": `^[^/\\]+$`}
		requiredPaths = append(requiredPaths, match[1])
	}
	queries := map[string]any{}
	for _, name := range op.Query {
		queries[name] = map[string]any{"type": []string{"string", "number", "boolean", "null"}}
	}
	requiredQuery := append([]string{}, op.RequiredQuery...)
	properties := map[string]any{"path_params": map[string]any{"type": "object", "properties": paths, "required": requiredPaths, "additionalProperties": false}, "query": map[string]any{"type": "object", "properties": queries, "required": requiredQuery, "additionalProperties": false}, "body": map[string]any{"type": "null"}}
	required := []string{}
	if len(requiredPaths) > 0 {
		required = append(required, "path_params")
	}
	if len(requiredQuery) > 0 {
		required = append(required, "query")
	}
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}
