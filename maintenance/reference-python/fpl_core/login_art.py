"""Packaged illustrations for the workshop login pages."""

from hashlib import sha256
from pathlib import Path

ART_DIRECTORY = Path(__file__).with_name('login_assets')
ACCENTS = {
    'visual-workshop': '#4d7668',
    'video-editor': '#52769b',
    'presentation-workshop': '#b95b3d',
    'thought-workshop': '#92713e',
    'galgame-workshop': '#826490',
    'audio-annotation': '#537969',
}


def workshop_art(application_id):
    key = application_id.removeprefix('dsh-')
    if key not in ACCENTS:
        key = 'visual-workshop'
    filename = key + '.webp'
    version = sha256((ART_DIRECTORY / filename).read_bytes()).hexdigest()[:12]
    artwork = (f'<img src="/__desktop/login-art/{filename}?v={version}" '
               'width="1536" height="1024" alt="" '
               'decoding="async" fetchpriority="high">')
    return artwork, ACCENTS[key]
