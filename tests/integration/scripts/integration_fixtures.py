"""Restore synthetic integration rows only before an isolated Core starts."""

from contextlib import closing
import hashlib
import io
import json
import sqlite3
import struct
import zipfile
import zlib


def prepared_integrations(data_root):
    """Only a fresh, single-account init may be seeded, before the first serve."""
    profiles = data_root / "accounts"
    if profiles.is_symlink() or not profiles.is_dir():
        raise RuntimeError("Expected an initialized synthetic account")
    entries = list(profiles.iterdir())
    if len(entries) != 1:
        raise RuntimeError("Expected one synthetic account")
    profile, = entries
    metadata = profile / "profile.json"
    receipt = data_root / "provisioning" / (profile.name + ".json")
    directory = profile / "integrations"
    database = directory / "integrations.sqlite3"
    paths = (profile, metadata, receipt.parent, receipt, directory, database)
    if any(p.is_symlink() or not p.exists() for p in paths) or not database.is_file():
        raise RuntimeError("Missing or linked synthetic profile inputs")
    identity = json.loads(metadata.read_text())
    provisioning = json.loads(receipt.read_text())
    owner = identity["account_id"]
    if (identity.get("schema_version") != 1 or not owner
            or hashlib.sha256(owner.encode()).hexdigest() != profile.name
            or provisioning.get("schema_version") != 1 or provisioning.get("account_id") != owner
            or provisioning.get("status") != "prepared"):
        raise RuntimeError("Expected the matching, never-started synthetic account")
    return directory


def seed_integration_catalog(data_root, core_source, *, application):
    directory = prepared_integrations(data_root)
    database = directory / "integrations.sqlite3"
    fixture = core_source / "internal/taskstore/testdata/integrations-read.sql"
    schema = json.loads((core_source / "internal/integrations/storage/source-schema.json").read_text())
    with closing(sqlite3.connect(database.resolve().as_uri() + "?mode=rw", uri=True)) as connection, connection:
        ledger = connection.execute("SELECT version,checksum FROM integration_migrations").fetchall()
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
        # The archived import receipt lists four original products. Keep it
        # intact and set the installed sample's display scope for this fixture.
        changed = connection.execute(
            "UPDATE integration_skills SET tags=? WHERE id='skill' AND owner_user_id='local-owner'",
            (json.dumps(["workshop:" + application]),),
        ).rowcount
        if changed != 1:
            raise RuntimeError("Synthetic Skill display scope missing")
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
