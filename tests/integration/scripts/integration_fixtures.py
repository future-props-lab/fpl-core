"""Restore synthetic integration rows only before an isolated Core starts."""

from contextlib import closing
import hashlib
import io
import json
import sqlite3
import struct
import zipfile
import zlib


def seed_integration_catalog(data_root, core_source):
    directory = data_root / "integrations"
    directory.mkdir(mode=0o700, exist_ok=True)
    database = directory / "integrations.sqlite3"
    fixture = core_source / "internal/taskstore/testdata/integrations-read.sql"
    if database.exists():
        schema = json.loads(
            (
                core_source / "internal/integrations/storage/source-schema.json"
            ).read_text()
        )
        with closing(sqlite3.connect(database)) as connection, connection:
            ledger = connection.execute(
                "SELECT version,checksum FROM integration_migrations"
            ).fetchall()
            if ledger != [(1, schema["checksum"])]:
                raise RuntimeError("Synthetic integration seed schema mismatch")
            tables = connection.execute(
                "SELECT name FROM sqlite_master WHERE type='table' "
                "AND name LIKE 'integration_%' AND name<>'integration_migrations'"
            ).fetchall()
            for (name,) in tables:
                quoted = '"' + name.replace('"', '""') + '"'
                if connection.execute("SELECT count(*) FROM " + quoted).fetchone()[0]:
                    raise RuntimeError("Synthetic integration seed target is not empty")
            for statement in fixture.read_text().splitlines():
                if statement.startswith('INSERT INTO "') and not statement.startswith(
                    'INSERT INTO "integration_migrations"'
                ):
                    connection.execute(statement)
    else:
        # Older committed fixtures explicitly prepare the source schema here.
        with closing(sqlite3.connect(database)) as connection, connection:
            connection.executescript(fixture.read_text())
    database.chmod(0o600)
    seed_skill_content(directory, database)


def seed_skill_content(directory, database):
    """Files and version metadata are synthetic and prepared before Core opens."""

    def chunk(kind, data):
        return (
            struct.pack("!I", len(data))
            + kind
            + data
            + struct.pack("!I", zlib.crc32(kind + data))
        )

    picture = (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", struct.pack("!2I5B", 1, 1, 8, 2, 0, 0, 0))
        + chunk(b"IDAT", zlib.compress(b"\0\x0c\x22\x38"))
        + chunk(b"IEND", b"")
    )
    content = {
        "SKILL.md": b"---\nname: Synthetic skill\ndescription: Synthetic file proof\n---\n# Native Skill file proof\n",
        "docs/说明.txt": "真实 Skill 版本中的中文文本。".encode(),
        "images/像素.png": picture,
    }
    root = directory / "accounts/local-owner/integrations/skills/skill/v1"
    if root.exists():
        raise RuntimeError("Synthetic Skill content already exists")
    archive = io.BytesIO()
    with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED) as zipped:
        for name, data in content.items():
            zipped.writestr(name, data)
            target = root / name
            target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            with target.open("xb") as file:
                file.write(data)
            target.chmod(0o600)
    with closing(sqlite3.connect(database)) as connection, connection:
        changed = connection.execute(
            "UPDATE integration_skill_versions SET content_sha256=?,file_count=?,expanded_bytes=? WHERE id='version' AND skill_id='skill' AND version='v1'",
            (
                hashlib.sha256(archive.getvalue()).hexdigest(),
                len(content),
                sum(map(len, content.values())),
            ),
        ).rowcount
        if changed != 1:
            raise RuntimeError("Synthetic Skill version seed missing")
