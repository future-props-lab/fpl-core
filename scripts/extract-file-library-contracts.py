"""Generate checked native compatibility fixtures from the owned file migration."""

from pathlib import Path
import sqlite3
import tempfile
from dsh_core_worker.file_library import MIGRATIONS
from dsh_core_worker.identity_schema import apply

root = Path(__file__).resolve().parents[1]
(root / ".local").mkdir(exist_ok=True)
with tempfile.TemporaryDirectory(
    prefix="library-schema-", dir=root / ".local"
) as directory:
    path = Path(directory) / "file-library.sqlite3"
    apply(path, "core-file-library", MIGRATIONS)
    with sqlite3.connect(path) as connection:
        fixture = (
            "-- Generated from the canonical Core file-library migration.\n"
            + "\n".join(connection.iterdump())
            + "\n"
        )
    (root / "internal/taskstore/testdata/file-library-schema.sql").write_text(fixture)
(root / "internal/taskstore/file_browser_schema.go").write_text(
    "package taskstore\n\n// Generated from the owned Python file-library-v1 migration.\n"
    + 'const legacyFileLibraryChecksum = "'
    + MIGRATIONS[0].checksum
    + '"\n'
)
