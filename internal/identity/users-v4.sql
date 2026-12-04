ALTER TABLE users ADD COLUMN go_local_owner INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX one_go_local_owner ON users(go_local_owner) WHERE go_local_owner=1;

INSERT INTO users(
 id,username,username_normalized,display_name,email,email_normalized,
 avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,
 status,is_platform_admin,platform_role,must_change_password,revision,
 last_login_at,created_at,updated_at,go_local_owner)
SELECT id,username,lower(username),display_name,NULL,NULL,'','','',COALESCE(password,''),
 CASE WHEN active=1 THEN 'active' ELSE 'disabled' END,
 CASE WHEN role='admin' THEN 1 ELSE 0 END,role,0,revision,NULL,
 strftime('%Y-%m-%d %H:%M:%f','now'),strftime('%Y-%m-%d %H:%M:%f','now'),legacy
FROM account;

CREATE TABLE account_session_v4 (
 digest TEXT PRIMARY KEY,account_id TEXT NOT NULL REFERENCES users(id),
 csrf TEXT NOT NULL,expires INTEGER NOT NULL,audience TEXT NOT NULL);
INSERT INTO account_session_v4 SELECT * FROM account_session;
DROP TABLE account_session;
ALTER TABLE account_session_v4 RENAME TO account_session;

CREATE TABLE account_application_v4 (
 account_id TEXT NOT NULL REFERENCES users(id),
 application_id TEXT NOT NULL REFERENCES app_client(id),
 PRIMARY KEY(account_id,application_id));
INSERT INTO account_application_v4 SELECT * FROM account_application;
DROP TABLE account_application;
ALTER TABLE account_application_v4 RENAME TO account_application;

CREATE TABLE app_login_v4 (
 digest TEXT PRIMARY KEY,account_id TEXT NOT NULL REFERENCES users(id),
 application_id TEXT NOT NULL REFERENCES app_client(id),expires INTEGER NOT NULL);
INSERT INTO app_login_v4 SELECT * FROM app_login;
DROP TABLE app_login;
ALTER TABLE app_login_v4 RENAME TO app_login;

CREATE TABLE identity_bridge_binding_v4 (
 bridge_id TEXT PRIMARY KEY,account_id TEXT NOT NULL REFERENCES users(id),
 application_id TEXT NOT NULL);
INSERT INTO identity_bridge_binding_v4 SELECT * FROM identity_bridge_binding;
DROP TABLE identity_bridge_binding;
ALTER TABLE identity_bridge_binding_v4 RENAME TO identity_bridge_binding;

DROP TABLE account;
