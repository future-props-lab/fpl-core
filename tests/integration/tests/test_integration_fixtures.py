"""A synthetic seed never replaces nonempty or mismatched integration state."""

from contextlib import closing
import hashlib
import json
from pathlib import Path
import sqlite3
import sys
import tempfile
import unittest

from suite_paths import CORE, SUITE
sys.path.insert(0, str(SUITE / "scripts"))
from integration_fixtures import seed_integration_catalog
from go_page_fixture import engine_paths


class IntegrationFixturesTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        owner = "test-owner"
        profile = self.root / "accounts" / hashlib.sha256(owner.encode()).hexdigest()
        directory = profile / "integrations"
        directory.mkdir(mode=0o700, parents=True)
        self.database = directory / "integrations.sqlite3"
        self.identity = {"schema_version": 1, "account_id": owner}
        (profile / "profile.json").write_text(json.dumps(self.identity))
        self.receipt = self.root / "provisioning" / (profile.name + ".json")
        self.receipt.parent.mkdir()
        self.receipt.write_text(json.dumps({**self.identity, "status": "prepared"}))

    def test_private_workshop_settings_only_supply_engine_paths(self):
        path = self.root / "local-source.json"
        self.assertEqual(engine_paths(path), {})
        path.write_text(json.dumps({
            "media_script": "/isolated/engine.py",
            "environment": {
                "FPL_AGENT_ENGINE_PYTHON": "/isolated/python",
                "FPL_MEDIA_ENGINE_SCRIPT": "/superseded.py",
                "FPL_AGENT_ENGINE_KEY": "unused",
                "GOWORK": "/another/workspace", "HOME": "/foreign/profile",
                "DSH_FPL_DATA_ROOT": "/foreign/root",
            },
        }))
        self.assertEqual(engine_paths(path), {
            "FPL_MEDIA_ENGINE_SCRIPT": "/isolated/engine.py", "FPL_AGENT_ENGINE_PYTHON": "/isolated/python",
        })

    def initialize_database(self):
        self.database.touch(mode=0o600)
        schema = json.loads((CORE / "internal/integrations/storage/source-schema.json").read_text())
        with closing(sqlite3.connect(self.database)) as db, db:
            for statement in schema["statements"]:
                db.execute(statement)
            db.execute("CREATE TABLE integration_migrations(version INTEGER,checksum TEXT)")
            db.execute("INSERT INTO integration_migrations VALUES(1,?)", (schema["checksum"],))
        return schema

    def test_seed_checks_empty_original_schema_and_refuses_existing_content(self):
        schema = self.initialize_database()
        seed_integration_catalog(self.root, CORE, application="audio-annotation")
        with self.assertRaisesRegex(RuntimeError, "not empty"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")
        with closing(sqlite3.connect(self.database)) as db:
            self.assertEqual(db.execute("SELECT count(*) FROM integration_tool_apis").fetchone()[0], 2)
            tags, = db.execute("SELECT tags FROM integration_skills WHERE id='skill'").fetchone()
            self.assertEqual(json.loads(tags), ["workshop:audio-annotation"])
            receipt, = db.execute("SELECT result FROM integration_transfer_receipts").fetchone()
            self.assertEqual(len(json.loads(receipt)["resources"][0]["targets"]), 4)
            self.assertEqual(db.execute("SELECT checksum FROM integration_migrations").fetchone()[0],
                             schema["checksum"])

    def test_seed_does_not_adopt_an_existing_wrong_ledger(self):
        with closing(sqlite3.connect(self.database)) as db:
            db.executescript("CREATE TABLE integration_migrations(version INTEGER,checksum TEXT);"
                             "INSERT INTO integration_migrations VALUES(1,'drift');")
        with self.assertRaisesRegex(RuntimeError, "mismatch"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")

    def test_never_writes_into_a_started_mismatched_or_ambiguous_account(self):
        self.initialize_database()
        for owner, status in [("another", "prepared"), ("test-owner", "ready")]:
            self.receipt.write_text(json.dumps({"account_id": owner, "status": status, "schema_version": 1}))
            with self.assertRaisesRegex(RuntimeError, "never-started"):
                seed_integration_catalog(self.root, CORE, application="audio-annotation")
        (self.root / "accounts" / "second").mkdir()
        with self.assertRaisesRegex(RuntimeError, "one synthetic"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")
        self.assertFalse((self.root / "integrations").exists())
        with closing(sqlite3.connect(self.database)) as db:
            self.assertEqual(db.execute("SELECT count(*) FROM integration_skills").fetchone()[0], 0)

    def test_requires_real_initialized_database_and_rejects_symlinks(self):
        with self.assertRaisesRegex(RuntimeError, "Missing or linked"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")
        self.assertFalse(self.database.exists())
        self.database.symlink_to(self.receipt)
        with self.assertRaisesRegex(RuntimeError, "Missing or linked"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")

    def test_seeded_database_and_files_are_private(self):
        self.initialize_database()
        seed_integration_catalog(self.root, CORE, application="audio-annotation")
        self.assertFalse((self.root / "integrations").exists())
        self.assertEqual(self.database.stat().st_mode & 0o777, 0o600)
        skill = self.database.parent / "accounts/local-owner/integrations/skills/skill/v1/SKILL.md"
        self.assertEqual(skill.stat().st_mode & 0o777, 0o600)
        with self.assertRaisesRegex(RuntimeError, "not empty"):
            seed_integration_catalog(self.root, CORE, application="audio-annotation")


if __name__ == "__main__":
    unittest.main()
