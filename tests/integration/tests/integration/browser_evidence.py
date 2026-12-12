"""Attach only the files published by a completed browser step, after checking the session."""

import zipfile

import pytest

MIME = {".png": "image/png", ".zip": "application/zip", ".json": "application/json"}


def attach_browser_file(path, evidence, secrets):
    # Never publish credentials even when the subprocess failed mid-run.
    if secrets and path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            for entry in archive.infolist():
                data = archive.read(entry)
                if any(secret in entry.filename or secret.encode() in data for secret in secrets):
                    pytest.fail("Archive still contains an active session field", pytrace=False)
    if path.suffix == ".json":
        text = path.read_text(encoding="utf-8")
        if any(secret in text for secret in secrets):
            pytest.fail("Browser report contains a session field", pytrace=False)
    evidence.attach(path, mime=MIME[path.suffix])


def check_browser_result(result, secrets):
    if result.returncode:
        message = result.stderr or ""
        for secret in secrets:
            message = message.replace(secret, "[redacted]")
        pytest.fail(message[-4000:] or "Browser run failed", pytrace=False)
