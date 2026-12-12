"""Exercise independent Go local-session challenges without publishing cookies or accounts."""

from http.client import HTTPConnection
import json
from urllib.parse import parse_qs, urlsplit

import pytest

import acceptance_paths  # Select this suite's scripts before importing its fixture.
from go_page_fixture import APPS, Fixture


def rejected_challenge(origin, sender, cookies, state):
    connection = HTTPConnection("127.0.0.1", urlsplit(origin).port, timeout=10)
    headers = {
        "Origin": sender,
        "Content-Type": "application/json",
        "Cookie": "; ".join(k + "=" + v for k, v in cookies.items()),
    }
    try:
        connection.request("POST", "/v1/app/local-session", json.dumps({"state": state}), headers)
        response = connection.getresponse()
        response.read()
        assert response.status == 403
        assert not response.getheader("Set-Cookie")
    finally:
        connection.close()


def check_local_session(fixture, app):
    origin = app["origin"]
    cookies = {}
    login, _ = fixture.request(origin, cookies, "POST", "/v1/app/login", {})
    state = parse_qs(urlsplit(login["url"]).query)["state"][0]
    rejected_challenge(origin, "http://127.0.0.1:1", cookies, state)
    fixture.request(origin, cookies, "POST", "/v1/app/local-session", {"state": state})
    current, _ = fixture.request(origin, cookies, "GET", "/v1/auth/me")
    expected, _ = fixture.request(origin, app["cookies"], "GET", "/v1/auth/me")
    if current != expected or not current or "core_session" in cookies:
        pytest.fail("Unexpected local account or shared session", pytrace=False)
    if any(key.endswith("_login_state") and value for key, value in cookies.items()):
        pytest.fail("Local login state was not cleared", pytrace=False)
    rejected_challenge(origin, origin, cookies, state)


@pytest.mark.twp("local-authorization.six-apps")
def test_local_authorization(twp_evidence):
    fixture = Fixture()
    try:
        fixture.prepare()
        assert len(fixture.apps) == 6 and set(fixture.apps) == set(APPS)
        receipts = []
        for name, app in fixture.apps.items():
            check_local_session(fixture, app)
            receipts.append({"application": name, "foreignOrigin": 403, "clearedState": 403,
                             "sameAccount": True, "sharedSession": False})
            twp_evidence.step(name, "错误来源及已清除挑战均被拒绝，本地会话保留原工坊账号。")
        receipt = fixture.directory / "authorization.json"
        receipt.write_text(json.dumps(receipts, indent=2))
        for path in (receipt, fixture.directory / "go-versions.json"):
            twp_evidence.attach(path, mime="application/json")
    finally:
        fixture.close()
