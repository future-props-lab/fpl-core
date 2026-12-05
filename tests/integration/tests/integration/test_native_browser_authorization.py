"""Existing Core account branch, with real login/approval and separate app DSH consent."""

from pathlib import Path
import hashlib, json, os, secrets, subprocess, sys, socket
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture, APPS


@pytest.mark.parametrize("application", list(APPS))
@pytest.mark.twp("native-authorization.existing-account")
def test_native_browser_authorization(twp_evidence, application):
    f = Fixture(applications=[])
    f.core_web = ROOT / "repos/fpl-core/web/dist"
    try:
        manifest = f.prepare()
        binary = f.build(application, APPS[application])
        with socket.socket() as reservation:
            reservation.bind(("127.0.0.1", 0))
            port = reservation.getsockname()[1]
        origin = "http://127.0.0.1:" + str(port)
        data_root = f.directory / ("authorized-" + application)
        f.apps[application] = {
            "origin": origin,
            "credentialFile": str(data_root / "plugin.json"),
            "control": {
                "binary": str(binary),
                "dataRoot": str(data_root),
                "webRoot": str(ROOT / "repos" / application / ".runtime/web"),
            },
        }

        username = "synthetic-install-admin"
        password = secrets.token_urlsafe(24)
        account, _ = f.request(
            f.core,
            f.apps["_core"]["cookies"],
            "POST",
            "/v1/identity/accounts",
            {
                "username": username,
                "password": password,
                "display_name": username,
                "role": "admin",
            },
        )
        verifier = secrets.token_urlsafe(48)
        created, _ = f.request(
            f.core,
            {},
            "POST",
            "/v1/setup/authorizations",
            {
                "profile": "Native browser authorization acceptance",
                "challenge": hashlib.sha256(verifier.encode()).hexdigest(),
                "applications": [
                    {
                        "id": "dsh-" + application,
                        "origin": f.apps[application]["origin"],
                        "expected_account": account["id"],
                    }
                ],
                "expected_account": account["id"],
            },
        )
        f.apps["_core"]["authorization"] = {
            **created,
            "username": username,
            "password": password,
            "accountId": account["id"],
            "verifier": verifier,
            "dataRoot": str(f.directory / ("authorized-" + application)),
            "application": application,
        }
        manifest.write_text(json.dumps(f.apps))
        manifest.chmod(0o600)
        twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
        twp_evidence.step(
            "Existing account explicitly signs in and approves Host proof in the browser",
            "Synthetic account provisioned only by fixture; production Host/browser never calls local session automatically. Service connection does not create DSH user credentials.",
        )
        output = f.directory / "native-browser-authorization"
        result = subprocess.run(
            [
                "node",
                "scripts/verify-native-authorization.mjs",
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
            "approval.png",
            "dsh-pending.png",
            "dsh-approved.png",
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
