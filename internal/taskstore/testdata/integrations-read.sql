-- Generated synthetic rows through canonical Core Database/ORM. No execution.
PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE integration_checks (
	id VARCHAR(36) NOT NULL, 
	owner_user_id VARCHAR(36) NOT NULL, 
	resource_kind VARCHAR(24) NOT NULL, 
	resource_id VARCHAR(36) NOT NULL, 
	resource_name VARCHAR(120) NOT NULL, 
	ok BOOLEAN NOT NULL, 
	status_code INTEGER, 
	latency_ms INTEGER NOT NULL, 
	summary VARCHAR(500) NOT NULL, 
	created_at DATETIME NOT NULL, 
	PRIMARY KEY (id)
);
INSERT INTO "integration_checks" VALUES('check','local-owner','tool_api','tool','Synthetic tool',0,500,7,'Redacted failure','2026-01-02 03:04:05.123456');
CREATE TABLE integration_external_connections (
	id VARCHAR(36) NOT NULL, 
	owner_user_id VARCHAR(36) NOT NULL, 
	provider VARCHAR(24) NOT NULL, 
	name VARCHAR(120) NOT NULL, 
	app_id VARCHAR(120) NOT NULL, 
	secret_ciphertext TEXT NOT NULL, 
	enabled BOOLEAN NOT NULL, 
	status VARCHAR(24) NOT NULL, 
	status_message VARCHAR(500) NOT NULL, 
	last_checked_at DATETIME, 
	revision INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	updated_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	UNIQUE (owner_user_id, name)
);
CREATE TABLE integration_mcp_servers (
	sensitive_result BOOLEAN NOT NULL, 
	id VARCHAR(36) NOT NULL, 
	owner_user_id VARCHAR(36) NOT NULL, 
	name VARCHAR(120) NOT NULL, 
	description VARCHAR(500) NOT NULL, 
	transport VARCHAR(24) NOT NULL, 
	url VARCHAR(1024) NOT NULL, 
	command VARCHAR(1024) NOT NULL, 
	arguments JSON NOT NULL, 
	cwd TEXT NOT NULL, 
	timeout_ms INTEGER NOT NULL, 
	headers_ciphertext TEXT NOT NULL, 
	header_keys JSON NOT NULL, 
	bearer_ciphertext TEXT NOT NULL, 
	environment_ciphertext TEXT NOT NULL, 
	environment_keys JSON NOT NULL, 
	tags JSON NOT NULL, 
	enabled BOOLEAN NOT NULL, 
	status VARCHAR(16) NOT NULL, 
	status_message VARCHAR(500) NOT NULL, 
	server_name VARCHAR(160) NOT NULL, 
	server_version VARCHAR(80) NOT NULL, 
	protocol_version VARCHAR(80) NOT NULL, 
	last_checked_at DATETIME, 
	revision INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	updated_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	CONSTRAINT uq_integration_mcp_account_name UNIQUE (owner_user_id, name)
);
INSERT INTO "integration_mcp_servers" VALUES(0,'mcp','local-owner','Synthetic MCP','','stdio','','synthetic-no-execution','["--inspect"]','',30000,'PRIVATE_HEADERS','["X-Key"]','PRIVATE_BEARER','PRIVATE_ENV','["SAMPLE_KEY"]','[]',1,'healthy','','','','',NULL,0,'2026-01-02 03:04:05.123456','2026-01-02 03:04:05.123456');
CREATE TABLE integration_mcp_tools (
	id VARCHAR(36) NOT NULL, 
	server_id VARCHAR(36) NOT NULL, 
	name VARCHAR(160) NOT NULL, 
	description VARCHAR(1000) NOT NULL, 
	input_schema JSON NOT NULL, 
	updated_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	CONSTRAINT uq_integration_mcp_tools_server_name UNIQUE (server_id, name), 
	FOREIGN KEY(server_id) REFERENCES integration_mcp_servers (id) ON DELETE CASCADE
);
INSERT INTO "integration_mcp_tools" VALUES('mcp-tool','mcp','sample','','{}','2026-01-02 03:04:05.123456');
CREATE TABLE integration_migrations (version INTEGER PRIMARY KEY, checksum TEXT NOT NULL);
INSERT INTO "integration_migrations" VALUES(1,'f47007522c2857f3a50b4695a295ee68f502c3052c8a3269c313df920c3d6908');
CREATE TABLE integration_skill_versions (
	id VARCHAR(36) NOT NULL, 
	skill_id VARCHAR(36) NOT NULL, 
	version VARCHAR(24) NOT NULL, 
	name VARCHAR(120) NOT NULL, 
	description VARCHAR(4000) NOT NULL, 
	storage_path VARCHAR(1024) NOT NULL, 
	content_sha256 VARCHAR(64) NOT NULL, 
	file_count INTEGER NOT NULL, 
	expanded_bytes INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	CONSTRAINT uq_integration_skill_versions_skill_version UNIQUE (skill_id, version), 
	FOREIGN KEY(skill_id) REFERENCES integration_skills (id) ON DELETE CASCADE
);
INSERT INTO "integration_skill_versions" VALUES('version','skill','v1','Synthetic skill','','PRIVATE_STORAGE','0000000000000000000000000000000000000000000000000000000000000000',1,1,'2026-01-02 03:04:05.123456');
CREATE TABLE integration_skills (
	id VARCHAR(36) NOT NULL, 
	owner_user_id VARCHAR(36) NOT NULL, 
	name VARCHAR(120) NOT NULL, 
	description VARCHAR(4000) NOT NULL, 
	default_version VARCHAR(24) NOT NULL, 
	latest_version VARCHAR(24) NOT NULL, 
	tags JSON DEFAULT '[]' NOT NULL, 
	enabled BOOLEAN NOT NULL, 
	status VARCHAR(16) NOT NULL, 
	status_message VARCHAR(500) NOT NULL, 
	revision INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	updated_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	CONSTRAINT uq_integration_skills_account_name UNIQUE (owner_user_id, name)
);
INSERT INTO "integration_skills" VALUES('skill','local-owner','Synthetic skill','','v1','v1','[]',0,'healthy','',0,'2026-01-02 03:04:05.123456','2026-01-02 03:04:05.123456');
CREATE TABLE integration_tool_apis (
	sensitive_result BOOLEAN NOT NULL, 
	id VARCHAR(36) NOT NULL, 
	owner_user_id VARCHAR(36) NOT NULL, 
	name VARCHAR(120) NOT NULL, 
	description VARCHAR(500) NOT NULL, 
	method VARCHAR(8) NOT NULL, 
	url VARCHAR(1024) NOT NULL, 
	auth_kind VARCHAR(16) NOT NULL, 
	auth_header_name VARCHAR(120) NOT NULL, 
	secret_ciphertext TEXT NOT NULL, 
	parameters_schema JSON NOT NULL, 
	query_template JSON NOT NULL, 
	body_template JSON, 
	tags JSON NOT NULL, 
	enabled BOOLEAN NOT NULL, 
	status VARCHAR(16) NOT NULL, 
	status_message VARCHAR(500) NOT NULL, 
	last_checked_at DATETIME, 
	revision INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	updated_at DATETIME NOT NULL, 
	PRIMARY KEY (id), 
	CONSTRAINT uq_integration_tool_apis_account_name UNIQUE (owner_user_id, name)
);
INSERT INTO "integration_tool_apis" VALUES(1,'tool','local-owner','Synthetic tool','','POST','https://example.invalid/tool','none','','CIPHERTEXT_NEVER_PUBLIC','{}','{}',NULL,'[]',1,'failed','PRIVATE_REMOTE_DETAIL',NULL,0,'2026-01-02 03:04:05.123456','2026-01-02 03:04:05.123456');
INSERT INTO "integration_tool_apis" VALUES(0,'foreign','another-owner','Foreign owner excluded','','GET','https://example.invalid/foreign','none','','','{}','{}',NULL,'[]',1,'unchecked','',NULL,0,'2026-01-02 03:04:05.123456','2026-01-02 03:04:05.123456');
CREATE TABLE integration_transfer_receipts (
	id VARCHAR(240) NOT NULL, 
	result JSON NOT NULL, 
	created_at DATETIME NOT NULL, 
	PRIMARY KEY (id)
);
INSERT INTO "integration_transfer_receipts" VALUES('resource-library:synthetic','{"id": "synthetic", "source_id": "removed-source", "repository": "example/synthetic", "revision": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "resource_id": "synthetic.skill", "digest": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "created_at": "2026-01-02T03:04:05.123456+00:00", "resources": [{"key": "skill", "resource_id": "synthetic.skill", "targets": ["\u89c6\u89c9\u521b\u4f5c\u5de5\u574a", "\u89c6\u9891\u526a\u8f91\u5de5\u574a", "\u6f14\u793a\u5de5\u574a", "\u601d\u7eea\u5de5\u574a"], "version": "1.0.0", "digest": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "kind": "skills", "name": "Synthetic skill", "integration_id": "skill", "enabled": false}]}','2026-01-02 03:04:05.123456');
CREATE INDEX ix_integration_tool_apis_owner_user_id ON integration_tool_apis (owner_user_id);
CREATE INDEX ix_integration_mcp_servers_owner_user_id ON integration_mcp_servers (owner_user_id);
CREATE INDEX ix_integration_mcp_tools_server_id ON integration_mcp_tools (server_id);
CREATE INDEX ix_integration_skills_owner_user_id ON integration_skills (owner_user_id);
CREATE INDEX ix_integration_skill_versions_skill_id ON integration_skill_versions (skill_id);
CREATE INDEX ix_integration_checks_created_at ON integration_checks (created_at);
CREATE INDEX ix_integration_checks_owner_user_id ON integration_checks (owner_user_id);
CREATE INDEX ix_integration_checks_resource_id ON integration_checks (resource_id);
CREATE INDEX ix_integration_checks_resource_kind ON integration_checks (resource_kind);
CREATE INDEX ix_integration_external_connections_owner_user_id ON integration_external_connections (owner_user_id);
COMMIT;
PRAGMA foreign_keys=ON;
