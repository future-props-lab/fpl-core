"""Extract real source archive staging outcomes using only private synthetic files."""

import base64
import hashlib
import io
import json
import stat
import tempfile
import zipfile
from pathlib import Path
from types import SimpleNamespace

from dsh_core_worker.integrations.clients.skill_archive import SkillArchiveStager
from dsh_core_worker.integrations.contracts.errors import IntegrationValidationError

ROOT = Path(__file__).resolve().parents[1] / "internal/integrations/skillarchive"
MD = b"---\nname: Synthetic skill\ndescription: Source archive proof\n---\n# Proof\n"


class LegacyName(zipfile.ZipInfo):
    def _encodeFilenameFlags(self):
        return self.filename.encode("cp437"), self.flag_bits & ~0x800


def archive(entries):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as target:
        for name, body, *options in entries:
            mode = options[0] if options else stat.S_IFREG | 0o600
            kind = (
                LegacyName
                if len(options) > 1 and options[1] == "legacy"
                else zipfile.ZipInfo
            )
            info = kind(name, (2026, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = mode << 16
            target.writestr(info, body)
    return out.getvalue()


cases = {
    "root": [("SKILL.md", MD), ("docs/说明.txt", "中文正文".encode()), ("empty/", b"")],
    "wrapper": [("package/SKILL.md", MD), ("package/docs/readme.txt", b"readme")],
    "normalize": [
        ("./package//SKILL.md", MD),
        ("package/./docs/readme.txt", b"readme"),
    ],
    "lowercase-root": [("skill.md", MD)],
    "lowercase-wrapper": [("package/skill.md", MD)],
    "multiple-roots": [("package/SKILL.md", MD), ("other/note.txt", b"other")],
    "duplicate": [("SKILL.md", MD), ("SKILL.md", MD)],
    "folded-duplicate": [("SKILL.md", MD), ("straße.txt", b"a"), ("STRASSE.txt", b"b")],
    "ancestor-collision": [("SKILL.md", MD), ("a", b"a"), ("a/b.txt", b"b")],
    "relative-escape": [("SKILL.md", MD), ("../escape.txt", b"x")],
    "absolute": [("SKILL.md", MD), ("/escape.txt", b"x")],
    "backslash": [("SKILL.md", MD), ("a\\escape.txt", b"x")],
    "drive": [("SKILL.md", MD), ("C:/escape.txt", b"x")],
    "link": [("SKILL.md", MD), ("link.txt", b"outside", stat.S_IFLNK | 0o777)],
    "legacy-encoding": [
        ("SKILL.md", MD),
        ("café.txt", b"legacy", stat.S_IFREG | 0o600, "legacy"),
    ],
    "long-unicode": [("SKILL.md", MD), ("长" * 70 + ".txt", b"long")],
    "directory-mode-file": [
        ("SKILL.md", MD),
        ("ordinary", b"plain", stat.S_IFDIR | 0o700),
    ],
    "empty": [("empty/", b"")],
    "missing-markdown": [("other.txt", b"other")],
    "invalid-metadata": [("SKILL.md", b"No frontmatter")],
    "large-markdown": [("SKILL.md", MD + b"x" * (256 << 10))],
}
rows = []
with tempfile.TemporaryDirectory(prefix="fpl-skill-source-archive-") as tmp:
    root = Path(tmp).resolve()
    stager = SkillArchiveStager(
        root,
        SimpleNamespace(
            fpl_skill_archive_max_bytes=20 << 20,
            fpl_skill_expanded_max_bytes=100 << 20,
            fpl_skill_max_files=1000,
        ),
    )
    for index, (label, entries) in enumerate(cases.items()):
        raw = archive(entries)
        file = root / f"{index}.zip"
        file.write_bytes(raw)
        destination = root / f"out-{index}"
        row = {
            "label": label,
            "archive": base64.b64encode(raw).decode(),
            "valid": False,
        }
        try:
            staged = stager._extract(file, destination, hashlib.sha256(raw).hexdigest())
            files = [
                {
                    "path": p.relative_to(destination).as_posix(),
                    "bytes": p.stat().st_size,
                    "sha256": hashlib.sha256(p.read_bytes()).hexdigest(),
                }
                for p in sorted(destination.rglob("*"))
                if p.is_file()
            ]
            row.update(
                valid=True,
                name=staged.name,
                description=staged.description,
                sha256=staged.sha256,
                expanded_bytes=staged.expanded_bytes,
                files=files,
            )
        except (
            IntegrationValidationError,
            ValueError,
            OSError,
            zipfile.BadZipFile,
            RuntimeError,
        ):
            pass
        rows.append(row)
(ROOT / "source-archives.json").write_text(
    json.dumps(rows, ensure_ascii=False, indent=2) + "\n"
)
print(f"Extracted {len(rows)} source ZIP outcomes")
