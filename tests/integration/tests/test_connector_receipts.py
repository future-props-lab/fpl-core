"""Synthetic native package failures; no installed service or real credentials."""

import hashlib
import io
import json
from pathlib import Path
import struct
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

from suite_paths import SUITE

with patch.object(sys, "path", [str(SUITE / "scripts"), *sys.path]):
    import connector_receipts as receipts


ROOT = Path("/synthetic-build-root")
APP = "thought-workshop"


def digest(data):
    return hashlib.sha256(data).hexdigest()


ARM = bytes.fromhex("cffaedfe0c000001") + bytes(24)
X64 = bytes.fromhex("cffaedfe07000001") + bytes(24)


def universal(*slices, wide=False):
    offset = 8 + len(slices) * (32 if wide else 20)
    result = struct.pack(">II", 0xcafebabf if wide else 0xcafebabe, len(slices))
    for data in slices:
        cpu = int.from_bytes(data[4:8], "little")
        result += struct.pack(">IIQQII" if wide else ">IIIII", cpu, 0, offset, len(data), 0, *([0] if wide else []))
        offset += len(data)
    return result + b"".join(slices)


def payload(*, omit=None, extra=None, link=None, media=ARM, platform="darwin-arm64"):
    binary = ARM if platform == "darwin-arm64" else X64
    tools = {tool: {"sha256": digest(media), "dependencies": []} for tool in ("ffmpeg", "ffprobe")}
    engines = [{"kind": kind, "directory": "engines/" + kind, "script": "engine.py", "python": "3.13.15"}
               for kind in ("agent", "media")]
    files = {"web/index.html": b"html", "bin/fpl-thought": binary,
             "media/manifest.json": json.dumps(tools).encode(), **{"media/bin/" + tool: media for tool in tools}}
    for engine in engines:
        for name in ("engine.py", "pyproject.toml", "uv.lock"):
            files[engine["directory"] + "/" + name] = b"fixture"
    files.update(extra or {})
    files.pop(omit, None)
    stream = io.BytesIO()
    with zipfile.ZipFile(stream, "w") as archive:
        for name, data in files.items():
            info = zipfile.ZipInfo(name)
            mode = 0o100700 if name.startswith(("bin/", "media/bin/")) else 0o100600
            info.external_attr = (0o120777 if name == link else mode) << 16
            archive.writestr(info, data)
    raw = stream.getvalue()
    return {
        "payload": "service.zip", "runtime": "go", "protocol": 2, "platforms": [platform],
        "media": {"directory": "media/bin", "tools": list(tools)}, "engines": engines,
        "web_root": "web", "executable": "bin/fpl-thought", "sha256": digest(raw), "byte_size": len(raw),
        "expanded_size": sum(map(len, files.values())), "files": {k: digest(v) for k, v in files.items()},
        "web_input_sha256": digest(b"web/index.html\0" + hashlib.sha256(b"html").digest()),
    }, raw


class ConnectorReceiptTests(unittest.TestCase):
    def test_minimal_verified_payload(self):
        receipts.check_payload(ROOT, APP, *payload())

    def test_media_must_support_the_declared_platform_even_with_matching_digests(self):
        for platform, wrong, right in (("darwin-arm64", X64, ARM), ("darwin-x64", ARM, X64)):
            for valid in (right, universal(wrong, right), universal(right, wrong, wide=True)):
                receipts.check_payload(ROOT, APP, *payload(platform=platform, media=valid))
            for bad in (b"media", wrong, right[:8], universal(wrong), universal(right)[:-1],
                        universal(right)[:-len(right)] + wrong, universal(right, wrong)[:-1]):
                with self.subTest(platform=platform, size=len(bad)), self.assertRaisesRegex(ValueError, "Mach-O"):
                    receipts.check_payload(ROOT, APP, *payload(platform=platform, media=bad))

    def test_rejects_wrong_platform_entry_or_limits(self):
        manifest, raw = payload()
        for field, bad in (("platforms", ["darwin-x64"]), ("platforms", ["windows-arm64"]),
                           ("executable", "bin/fpl-visual"), ("runtime", "python"), ("byte_size", 1),
                           ("expanded_size", 1), ("sha256", "a" * 64), ("web_input_sha256", "a" * 64)):
            with self.subTest(field=field), self.assertRaises(ValueError):
                receipts.check_payload(ROOT, APP, {**manifest, field: bad}, raw)

    def test_checks_inventory_digest_and_engine_locks(self):
        manifest, raw = payload()
        manifest["files"]["web/index.html"] = digest(b"changed")
        with self.assertRaisesRegex(ValueError, "member digest"):
            receipts.check_payload(ROOT, APP, manifest, raw)
        for name in ("web/index.html", "engines/agent/uv.lock", "media/bin/ffmpeg"):
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, "inventory"):
                receipts.check_payload(ROOT, APP, *payload(omit=name))
        with self.assertRaisesRegex(ValueError, "Media dependencies"):
            receipts.check_payload(ROOT, APP, *payload(extra={"media/bin/ffprobe": ARM + b"replaced"}))

    def test_rejects_unsafe_members_even_with_matching_digests(self):
        for name in ("web/../evil", "/web/item", "web/.env.test", "web/.runtime/source",
                     "web/service-installation.json", "web/plugin.json", "web/venv/site", "web/x\\item"):
            with self.subTest(name=name), self.assertRaises(ValueError):
                receipts.check_payload(ROOT, APP, *payload(extra={name: b"unwanted"}))
        with self.assertRaisesRegex(ValueError, "type or mode"):
            receipts.check_payload(ROOT, APP, *payload(link="web/index.html"))

    def test_rejects_private_build_paths_but_allows_sanitizer(self):
        receipts.check_content(rb"(?:/Users/|/home/)", ROOT)
        for data in (b"/Users/fixture/workspace", b"/synthetic-build-root/subdir", b"/private/var/folders/x"):
            with self.subTest(data=data), self.assertRaises(ValueError):
                receipts.check_content(data, ROOT)

    def test_tar_rejects_duplicates_links_and_outside_paths(self):
        for name, kind in (("package/x", tarfile.REGTYPE), ("package/y", tarfile.SYMTYPE),
                           ("package/z", tarfile.LNKTYPE), ("other/file", tarfile.REGTYPE)):
            archive = io.BytesIO()
            with tarfile.open(fileobj=archive, mode="w:gz") as tar:
                tar.addfile(tarfile.TarInfo("package/x"))
                item = tarfile.TarInfo(name)
                item.type = kind
                tar.addfile(item)
            with self.subTest(name=name), self.assertRaises(ValueError):
                receipts.read_package(archive.getvalue(), ROOT)

    def test_development_link_or_wrong_name(self):
        source = {"name": "@dsh-plugin-fpl/dsh-core", "engines": {"dsh": "0.2.2-rc.1 || 0.2.2-rc.5"}}
        for change in ({"name": "other"}, {"devDependencies": {"tool": "link:.runtime/core-source"}}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                receipts.check_metadata({**source, **change}, source)

    def test_legacy_connector_receipts_do_not_prove_native_payloads(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(receipts, "provider_revisions", return_value={}):
            path = Path(tmp) / "packages.json"
            path.write_text(json.dumps([{"id": app} for app in receipts.PROVIDERS]))
            with self.assertRaisesRegex(ValueError, "native connector receipts"):
                receipts.verify_connectors(ROOT, path, Path(tmp))


if __name__ == "__main__":
    unittest.main()
