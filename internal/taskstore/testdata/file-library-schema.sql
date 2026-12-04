-- Generated from the canonical Core file-library migration.
BEGIN TRANSACTION;
CREATE TABLE _fpl_service_schema (
            position INTEGER PRIMARY KEY, service TEXT NOT NULL,
            version TEXT NOT NULL UNIQUE, checksum TEXT NOT NULL);
INSERT INTO "_fpl_service_schema" VALUES(0,'core-file-library','file-library-v1','b643a8924a52bbe1df340c09ff4d34429be02f3b01d89890cc15e2d6607c54c9');
CREATE TABLE library_entries(resource_id TEXT PRIMARY KEY,folder_id TEXT,source TEXT NOT NULL,metadata TEXT NOT NULL);
CREATE TABLE library_folders(id TEXT PRIMARY KEY,parent_id TEXT,name TEXT NOT NULL,source TEXT NOT NULL,metadata TEXT NOT NULL);
CREATE INDEX library_folder_parent ON library_folders(parent_id,name);
CREATE INDEX library_entry_folder ON library_entries(folder_id,resource_id);
COMMIT;
