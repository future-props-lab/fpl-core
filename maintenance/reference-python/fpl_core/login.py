"""Branded login UI, packaged with Core so it works before React loads.

Follows the original FPL auth card: brand, raised fields and accent focus ring.
"""
import html
import json
from pathlib import Path
from string import Template

from .login_art import workshop_art


def login_document(title, state, destination, *, application_id='', local_enabled=False):
    artwork, accent = workshop_art(application_id)
    config = json.dumps({'state': state, 'destination': destination}).replace('<', '\\u003c')
    directory = Path(__file__).parent
    return Template((directory / 'login.html').read_text()).substitute(
        title=html.escape(title), accent=accent, artwork=artwork,
        css=(directory / 'login.css').read_text(),
        script=(directory / 'login.js').read_text(), config=config,
        local_hidden='' if local_enabled else 'hidden',
    )
