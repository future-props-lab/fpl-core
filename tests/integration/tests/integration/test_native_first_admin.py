"""Actual first-account browser form with production default session policy."""

from pathlib import Path
import json, secrets, subprocess, sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture


@pytest.mark.twp("native-authorization.first-admin")
def test_native_first_admin(twp_evidence):
    f = Fixture(applications=[])
    f.development_local = False
    try:
        f.snapshot_sources()
        binary = f.build("fpl-core", "fpl-core")
        data = f.directory / "first-admin-core"
        web = ROOT / "repos/fpl-core/web/dist"
        subprocess.run(
            [str(binary), "init", "--data-root", str(data)],
            check=True,
            capture_output=True,
            env=f.env,
        )
        origin = f.start(binary, data, 0, web)
        link = json.loads(
            subprocess.check_output(
                [str(binary), "bootstrap-link", "--data-root", str(data)],
                env=f.env,
                text=True,
            )
        )
        assert link["needs_setup"] is True
        manifest = f.directory / "private-first-admin.json"
        manifest.write_text(
            json.dumps(
                {
                    "origin": origin,
                    "binary": str(binary),
                    "dataRoot": str(data),
                    "webRoot": str(web),
                    "link": link,
                    "username": "native-first-admin",
                    "password": secrets.token_urlsafe(24),
                }
            )
        )
        manifest.chmod(0o600)
        twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
        twp_evidence.step(
            "Production Go Core rejects virtual login and accepts a user-filled first-admin form",
            "Private proof URL is never attached or logged; browser removes fragment before trace capture. Real password login and same-root restart follow; 0 models.",
        )
        output = f.directory / "first-admin-browser"
        result = subprocess.run(
            [
                "node",
                "scripts/verify-native-first-admin.mjs",
                str(manifest),
                str(output),
            ],
            cwd=ROOT,
            env=f.env,
            capture_output=True,
            text=True,
            timeout=150,
        )
        for name in (
            "first-admin-form.png",
            "first-admin-created.png",
            "first-admin-restarted.png",
            "failure.png",
            "browser.json",
            "trace.zip",
        ):
            path = output / name
            if path.exists():
                twp_evidence.attach(
                    path,
                    mime={
                        ".png": "image/png",
                        ".json": "application/json",
                        ".zip": "application/zip",
                    }[path.suffix],
                )
        assert result.returncode == 0, result.stderr[-4000:]
    finally:
        f.close()
