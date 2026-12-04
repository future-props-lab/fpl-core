package taskstore

import (
	"fmt"
	"time"
)

var integrationJSONFields = map[string]bool{"parameters_schema": true, "query_template": true, "body_template": true, "tags": true, "enabled": true, "sensitive_result": true, "has_secret": true, "arguments": true, "header_keys": true, "has_bearer_token": true, "environment_keys": true, "ok": true}

type integrationReadQuery struct{ query, count, history string }

var integrationReadQueries = map[string]integrationReadQuery{
	"tool-apis": {
		query: `SELECT id,name,description,method,url,auth_kind,auth_header_name,json(CASE WHEN secret_ciphertext<>'' THEN 'true' ELSE 'false' END) AS has_secret,CASE WHEN secret_ciphertext<>'' THEN '已设置' ELSE '' END AS secret_hint,parameters_schema,query_template,body_template,tags,json(CASE WHEN enabled THEN 'true' ELSE 'false' END) AS enabled,json(CASE WHEN sensitive_result THEN 'true' ELSE 'false' END) AS sensitive_result,status,status_message,CAST(last_checked_at AS TEXT) AS last_checked_at,revision,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at FROM integration_tool_apis WHERE owner_user_id=? ORDER BY updated_at DESC,name`,
		count: `SELECT count(*) FROM integration_checks WHERE owner_user_id=? AND resource_kind='tool_api' AND created_at>=strftime('%Y-%m-%d 00:00:00','now')`, history: "tool_api"},
	"mcp": {
		query: `SELECT id,name,description,transport,url,command,arguments,cwd,timeout_ms,header_keys,json(CASE WHEN bearer_ciphertext<>'' THEN 'true' ELSE 'false' END) AS has_bearer_token,CASE WHEN bearer_ciphertext<>'' THEN '已设置' ELSE '' END AS bearer_hint,environment_keys,tags,json(CASE WHEN enabled THEN 'true' ELSE 'false' END) AS enabled,json(CASE WHEN sensitive_result THEN 'true' ELSE 'false' END) AS sensitive_result,status,status_message,server_name,server_version,protocol_version,(SELECT count(*) FROM integration_mcp_tools t WHERE t.server_id=s.id) AS tool_count,CAST(last_checked_at AS TEXT) AS last_checked_at,revision,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at FROM integration_mcp_servers s WHERE owner_user_id=? ORDER BY updated_at DESC,name`,
		count: `SELECT count(*) FROM integration_mcp_tools t JOIN integration_mcp_servers s ON s.id=t.server_id WHERE s.owner_user_id=?`, history: "mcp"},
	"skills": {
		query: `SELECT id,name,description,default_version,latest_version,(SELECT count(*) FROM integration_skill_versions v WHERE v.skill_id=s.id) AS version_count,tags,json(CASE WHEN enabled THEN 'true' ELSE 'false' END) AS enabled,status,status_message,revision,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at FROM integration_skills s WHERE owner_user_id=? ORDER BY updated_at DESC,name`,
		count: `SELECT count(*) FROM integration_skill_versions v JOIN integration_skills s ON s.id=v.skill_id WHERE s.owner_user_id=?`},
}

func integrationDates(row map[string]any) error {
	for _, key := range []string{"created_at", "updated_at", "last_checked_at"} {
		value, ok := row[key]
		if !ok || value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("集成时间字段无效")
		}
		var parsed time.Time
		var err error
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05.999999999-07:00"} {
			parsed, err = time.Parse(layout, text)
			if err == nil {
				break
			}
		}
		if err != nil {
			return fmt.Errorf("原集成时间不可读，未改写")
		}
		row[key] = integrationTimestamp(parsed)
	}
	return nil
}
func integrationTimestamp(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond() != 0 {
		return t.Format("2006-01-02T15:04:05.000000Z")
	}
	return t.Format("2006-01-02T15:04:05Z")
}
