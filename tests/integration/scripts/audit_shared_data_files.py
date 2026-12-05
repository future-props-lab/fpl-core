"""Read-only checks of published originals against provider migration SHA-256 receipts."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASE = Path.home() / 'Library/Application Support/FPL'
CONTROL = BASE / 'desktop-recovery-20261127'
OUTPUT = ROOT / '.local/shared-data'
PRODUCTS = ['visual-workshop','video-editor','presentation-workshop','thought-workshop','galgame-workshop','audio-annotation']


def mutable(relative):
    path = Path(relative)
    return path.suffix in {'.db', '.sqlite3'} or path.name.endswith(('-wal','-shm','.lock')) or relative in {
        'identity.json', 'core.json', 'plugin.json', 'maintenance-launch.json', 'product-snapshot.json',
    } or relative.endswith('/local-models/models.json')


def check(item):
    root, relative, expected = item
    path = root / relative
    if path.is_symlink() or not path.is_file(): return (relative, 'missing_or_symlink')
    with path.open('rb') as stream:
        actual = hashlib.file_digest(stream, 'sha256').hexdigest()
    return None if actual == expected else (relative, 'changed')


def main():
    OUTPUT.mkdir(parents=True, exist_ok=True)
    results = {}
    with ThreadPoolExecutor(max_workers=4) as pool:
        for repo in PRODUCTS:
            identity = 'dsh-' + repo
            migration = CONTROL / 'converted' / (identity + '-migration')
            live = BASE / identity
            app = json.loads((migration / 'snapshots.json').read_text())['app']
            core = json.loads((migration / 'source-core/product-snapshot.json').read_text())['files']
            for kind, root, manifest in [('business', live, app), ('core', live / 'embedded-core', core)]:
                items = [(root, rel, digest) for rel, digest in manifest.items() if not mutable(rel)]
                print(repo, kind, 'checking', len(items), 'original files', flush=True)
                failures = [result for result in pool.map(check, items) if result]
                results[repo + '/' + kind] = {'checked':len(items), 'failures':failures}
                (OUTPUT / 'original-file-verification.json').write_text(json.dumps(results, indent=2))
                print(repo, kind, 'checked', len(items), 'differences', len(failures), flush=True)


if __name__ == '__main__':
    main()
