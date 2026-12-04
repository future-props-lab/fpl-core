CREATE TABLE identity_go_legacy_invites (
 invite_id TEXT PRIMARY KEY REFERENCES registration_invite_codes(id),
 original_digest TEXT NOT NULL UNIQUE
 CHECK(length(original_digest)=64 AND original_digest NOT GLOB '*[^0-9a-f]*')
);

INSERT INTO registration_invite_codes(
 id,name,code_hash,code_hint,secret_ciphertext,enabled,max_uses,used_count,
 validity_days,expires_at,deleted_at,revision,created_at,updated_at)
SELECT substr(digest,1,8)||'-'||substr(digest,9,4)||'-5'||substr(digest,14,3)||'-8'||substr(digest,18,3)||'-'||substr(digest,21,12),
 '开发版单次邀请',digest,'legacy-'||substr(digest,1,8),'',1,1,0,1,
 strftime('%Y-%m-%dT%H:%M:%fZ',expires,'unixepoch'),NULL,0,
 strftime('%Y-%m-%dT%H:%M:%fZ',expires-86400,'unixepoch'),
 strftime('%Y-%m-%dT%H:%M:%fZ',expires-86400,'unixepoch')
FROM account_invite;

INSERT INTO identity_go_legacy_invites(invite_id,original_digest)
SELECT substr(digest,1,8)||'-'||substr(digest,9,4)||'-5'||substr(digest,14,3)||'-8'||substr(digest,18,3)||'-'||substr(digest,21,12),digest
FROM account_invite;

DROP TABLE account_invite;
