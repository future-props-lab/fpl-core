"""Public login contracts against every workshop's actual embedded gateway.

Run with the six application Python roots and repos/fpl-core/python on PYTHONPATH.
"""
import re
import time
from importlib import import_module
from http.cookies import SimpleCookie
from urllib.parse import parse_qs, urlsplit

import pytest
from fastapi.testclient import TestClient

APPS = [
    ('visual-workshop', 'visual'), ('video-editor', 'video'),
    ('presentation-workshop', 'presentation'), ('thought-workshop', 'thought'),
    ('galgame-workshop', 'galgame'), ('audio-annotation', 'annotation'),
]


def handoff(client):
    response = client.post('/v1/app/login')
    assert response.status_code == 200, response.text
    url = response.json()['url']
    return url, parse_qs(urlsplit(url).query)['state'][0]


def assert_session_lifetime(response, host, slug, seconds):
    headers = response.headers.get_list('set-cookie')
    session_header = next(value for value in headers if '; HttpOnly;' in value)
    csrf_header = next(value for value in headers
                       if value.startswith('dsh_' + slug.replace('-', '_') + '_csrf='))
    for header in (session_header, csrf_header):
        assert f'Max-Age={seconds};' in header
    token = next(iter(SimpleCookie(session_header).values())).value
    session = host.accounts.session(token, audience=host.options.identity_id or host.options.application_id)
    assert session is not None
    assert abs(session['expires'] - int(time.time()) - seconds) <= 5


@pytest.mark.parametrize('slug,module', APPS)
def test_workshop_local_and_password_entry(tmp_path, slug, module):
    root = tmp_path / slug
    host = import_module(f'fpl_{module}.embedded').prepare(root, 19870)
    app = import_module(f'fpl_{module}.gateway').create_app(
        root, port=19870, run_worker=False, embedded_core=host,
        launch_secret='isolated-login-preview-secret',
    )
    origin = 'http://127.0.0.1:19870'
    with TestClient(app, base_url=origin, headers={'Origin': origin}) as client:
        assert client.get('/v1/auth/me').status_code == 401
        url, state = handoff(client)
        page = client.get(url)
        assert page.status_code == 200
        assert '本地进入' in page.text and '本机所有者可重新打开' not in page.text
        assert '<div class="local-option" hidden>' not in page.text
        assert page.headers['cache-control'] == 'no-store'
        art_url = re.search(r'src="(/__desktop/login-art/[^" ]+)"', page.text).group(1)
        illustration = client.get(art_url)
        assert illustration.status_code == 200
        assert illustration.headers['content-type'] == 'image/webp'
        assert len(illustration.content) > 10000
        assert client.get('/__desktop/login-art/unknown.webp').status_code == 404
        assert client.get('/__desktop/login-art/prompts.json').status_code == 404
        for body in ({}, {'state': 'wrong'}, {'state': '中文'}, {'state': ['invalid']}):
            assert client.post('/v1/app/local-session', json=body).status_code == 403
        assert client.post('/v1/app/local-session', content='{broken').status_code == 422
        assert client.post('/v1/app/local-session', json={'state': state}, headers={'Origin': 'https://elsewhere.invalid'}).status_code == 403
        assert client.post('/v1/app/local-session', json={'state': state}, headers={'Host': 'localhost:19870'}).status_code == 403
        assert client.post('/v1/app/local-session', json={'state': state}, headers={'Sec-Fetch-Site': 'cross-site'}).status_code == 403
        entered = client.post('/v1/app/local-session', json={'state': state})
        assert entered.status_code == 200, entered.text
        assert_session_lifetime(entered, host, slug, 2592000)
        identity = client.get('/v1/auth/me').json()['user']
        assert identity['is_platform_admin']
        assert client.get('/v1/core/identity/me').json()['account']['id'] == host.accounts.initial['id']
        csrf_name = 'dsh_' + slug.replace('-', '_') + '_csrf'
        csrf = client.cookies.get(csrf_name)
        assert csrf
        assert client.post('/v1/app/local-session', json={'state': state}).status_code == 403
        assert client.post('/__desktop/session', headers={'x-fpl-launch': 'wrong'}).status_code == 401
        assert client.post('/v1/core/session/local', headers={'X-CSRF-Token': csrf}).status_code == 403
        assert client.post('/v1/auth/logout', headers={'X-CSRF-Token': csrf}).status_code == 200
        assert client.get('/v1/auth/me').status_code == 401
        _, state = handoff(client)
        assert client.post('/v1/app/local-session', json={'state': state}).status_code == 200
        assert client.get('/v1/auth/me').json()['user']['id'] == identity['id']
        csrf = client.cookies.get(csrf_name)
        assert client.post('/v1/auth/logout', headers={'X-CSRF-Token': csrf}).status_code == 200
        account = host.accounts.create('login-reader', 'Reader', 'isolated-password-123')
        _, state = handoff(client)
        assert client.post('/v1/app/password-session', json={'state': state, 'username': 'login-reader', 'password': 'wrong'}).status_code == 401
        password_entry = client.post('/v1/app/password-session', json={'state': state, 'username': 'login-reader', 'password': 'isolated-password-123'})
        assert password_entry.status_code == 200
        assert_session_lifetime(password_entry, host, slug, 86400)
        assert client.get('/v1/auth/me').json()['user']['id'] == account['id']
        assert client.get('/v1/core/identity/accounts').status_code == 403
        launched = client.post('/__desktop/session', headers={'x-fpl-launch': 'isolated-login-preview-secret'})
        assert launched.status_code == 200, launched.text
        assert_session_lifetime(launched, host, slug, 2592000)
        assert client.post('/__desktop/session', headers={'x-fpl-launch': 'isolated-login-preview-secret'}).status_code == 401


def test_non_desktop_instance_does_not_offer_local_entry(tmp_path):
    from fpl_presentation.embedded import prepare
    from fpl_presentation.gateway import create_app

    host = prepare(tmp_path, 19870)
    app = create_app(tmp_path, port=19870, run_worker=False, embedded_core=host)
    with TestClient(app, base_url='http://127.0.0.1:19870', headers={'Origin': 'http://127.0.0.1:19870'}) as client:
        url, state = handoff(client)
        assert '<div class="local-option" hidden>' in client.get(url).text
        assert client.post('/v1/app/local-session', json={'state': state}).status_code == 404


def test_login_document_escapes_untrusted_values():
    from fpl_core.login import login_document

    rendered = login_document('<script>title</script>', '</script><script>evil()</script>', '/safe')
    assert '&lt;script&gt;title&lt;/script&gt;' in rendered
    assert '</script><script>evil()' not in rendered
    assert '\\u003c/script>' in rendered
