"""A synthetic seed never replaces nonempty or mismatched integration state."""

from contextlib import closing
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
        directory = self.root / "integrations"
        directory.mkdir(mode=0o700)
        self.database = directory / "integrations.sqlite3"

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

    def test_seed_checks_empty_original_schema_and_refuses_existing_content(self):
        schema = json.loads((CORE / "internal/integrations/storage/source-schema.json").read_text())
        with closing(sqlite3.connect(self.database)) as db, db:
            for statement in schema["statements"]:
                db.execute(statement)
            db.execute("CREATE TABLE integration_migrations(version INTEGER,checksum TEXT)")
            db.execute("INSERT INTO integration_migrations VALUES(1,?)", (schema["checksum"],))
        seed_integration_catalog(self.root, CORE)
        with self.assertRaisesRegex(RuntimeError, "not empty"):
            seed_integration_catalog(self.root, CORE)
        with closing(sqlite3.connect(self.database)) as db:
            self.assertEqual(db.execute("SELECT count(*) FROM integration_tool_apis").fetchone()[0], 2)
            self.assertEqual(db.execute("SELECT checksum FROM integration_migrations").fetchone()[0],
                             schema["checksum"])

    def test_seed_does_not_adopt_an_existing_wrong_ledger(self):
        with closing(sqlite3.connect(self.database)) as db:
            db.executescript("CREATE TABLE integration_migrations(version INTEGER,checksum TEXT);"
                             "INSERT INTO integration_migrations VALUES(1,'drift');")
        with self.assertRaisesRegex(RuntimeError, "mismatch"):
            seed_integration_catalog(self.root, CORE)

    def test_new_database_and_files_are_private(self):
        seed_integration_catalog(self.root, CORE)
        self.assertEqual(self.database.stat().st_mode & 0o777, 0o600)
        skill = self.database.parent / "accounts/local-owner/integrations/skills/skill/v1/SKILL.md"
        self.assertEqual(skill.stat().st_mode & 0o777, 0o600)
        with self.assertRaisesRegex(RuntimeError, "not empty"):
            seed_integration_catalog(self.root, CORE)


if __name__ == "__main__":
    unittest.main()
