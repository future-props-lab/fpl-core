"""A synthetic seed never replaces nonempty or mismatched integration state."""

import importlib.util
import json
import sqlite3
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location(
    "integration_fixtures", ROOT / "scripts/integration_fixtures.py"
)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def test_seed_checks_empty_original_schema_and_refuses_existing_content(tmp_path):
    source = ROOT / "repos/fpl-core"
    schema = json.loads(
        (source / "internal/integrations/storage/source-schema.json").read_text()
    )
    directory = tmp_path / "integrations"
    directory.mkdir(mode=0o700)
    database = directory / "integrations.sqlite3"
    with sqlite3.connect(database) as connection:
        for statement in schema["statements"]:
            connection.execute(statement)
        connection.execute(
            "CREATE TABLE integration_migrations(version INTEGER,checksum TEXT)"
        )
        connection.execute(
            "INSERT INTO integration_migrations VALUES(1,?)", (schema["checksum"],)
        )
    module.seed_integration_catalog(tmp_path, source)
    with pytest.raises(RuntimeError, match="not empty"):
        module.seed_integration_catalog(tmp_path, source)
    with sqlite3.connect(database) as connection:
        assert (
            connection.execute("SELECT count(*) FROM integration_tool_apis").fetchone()[
                0
            ]
            == 2
        )
        assert (
            connection.execute(
                "SELECT checksum FROM integration_migrations"
            ).fetchone()[0]
            == schema["checksum"]
        )


def test_seed_does_not_adopt_an_existing_wrong_ledger(tmp_path):
    directory = tmp_path / "integrations"
    directory.mkdir(mode=0o700)
    database = directory / "integrations.sqlite3"
    with sqlite3.connect(database) as connection:
        connection.executescript(
            "CREATE TABLE integration_migrations(version INTEGER,checksum TEXT);"
            "INSERT INTO integration_migrations VALUES(1,'drift');"
        )
    with pytest.raises(RuntimeError, match="mismatch"):
        module.seed_integration_catalog(tmp_path, ROOT / "repos/fpl-core")
