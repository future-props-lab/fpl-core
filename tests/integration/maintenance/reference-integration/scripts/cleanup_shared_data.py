"""Retire explicitly enumerated data copies after provider and original-file verification.

Default is audit-only. Never follows symlinks or scans arbitrary home directories.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import fcntl
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import time

ROOT = Path(__file__).resolve().parents[1]
BASE = Path.home() / 'Library/Application Support'
RECOVERY = BASE / 'FPL/desktop-recovery-20261127'
REPORT = ROOT / '.runtime/shared-data-control'
PRODUCTS = [('visual-workshop','fpl_visual'),('video-editor','fpl_video'),
            ('presentation-workshop','fpl_presentation'),('thought-workshop','fpl_thought'),
            ('galgame-workshop','fpl_galgame'),('audio-annotation','fpl_annotation')]


def save(name, value):
    REPORT.mkdir(parents=True, exist_ok=True, mode=0o700)
    path = REPORT / name
    path.write_text(json.dumps(value, indent=2, ensure_ascii=False)); path.chmod(0o600)


def command(repo, module, *arguments):
    result = subprocess.run([str(ROOT / "repos" / repo / '.runtime/venv/bin/python'), '-m', module, *map(str, arguments)],
        env={**os.environ, 'PYTHONPATH':str(ROOT / "repos" / repo / 'maintenance/reference-python') + ':' + str(ROOT / 'repos/fpl-core/python')},
        text=True, capture_output=True)
    if result.returncode: raise RuntimeError(result.stderr.splitlines()[-1])
    return json.loads(result.stdout)


def core_audit(source, targets):
    args = ['--source', source]
    for target in targets: args.extend(['--target', target])
    return command('video-editor', 'fpl_core.storage_audit', *args)


def file_digest(path):
    with path.open('rb') as stream: return hashlib.file_digest(stream, 'sha256').hexdigest()


def check_originals(source, manifests, *, core=False):
    expected = {}
    for manifest in manifests:
        for relative, digest in manifest.items(): expected.setdefault(relative, set()).add(digest)
    checks = []
    # Metadata is covered by provider record checks or intentionally retired credentials.
    metadata = {'identity.json','owner.json','core.json','plugin.json','maintenance-launch.json',
                'video-link-invitation.json','instance','product-snapshot.json','.dsh-fpl-storage.json','service.json','.DS_Store'}
    excluded = {'__pycache__','.service','environments','uv-cache'}
    ignored = []
    for parent, dirs, files in os.walk(source, followlinks=False):
        dirs[:] = [name for name in dirs if name not in excluded]
        for name in files:
            path = Path(parent) / name; relative = str(path.relative_to(source))
            if path.is_symlink(): raise ValueError('来源包含符号链接：' + str(path))
            if path.suffix in {'.db','.sqlite3'} or name.endswith(('-wal','-shm','.lock','.log')) or name in metadata:
                continue
            if core and ('access' in path.relative_to(source).parts or 'setup' in path.relative_to(source).parts or name == 'models.json'):
                continue
            if relative not in expected:
                ignored.append(relative)
            else: checks.append((path, expected[relative]))
    def check(item):
        path, expected_hashes = item
        return None if file_digest(path) in expected_hashes else str(path.relative_to(source))
    with ThreadPoolExecutor(max_workers=4) as pool:
        differences = [x for x in pool.map(check, checks) if x]
    return {'checked':len(checks),'unknown':ignored,'different':differences}


def candidates(repo):
    identity = 'dsh-' + repo
    return [ROOT / "repos" / repo / '.runtime/hot-dev/state', ROOT / "repos" / repo / '.runtime/application',
            BASE / 'DSH-FPL/workshops' / identity, RECOVERY / 'originals' / identity,
            RECOVERY / 'desktop-before' / identity, RECOVERY / 'live-before' / identity,
            RECOVERY / 'runtime-before' / identity,
            RECOVERY / 'converted' / (identity + '-migration')]


def snapshot_unchanged(directory, cutoff):
    """Frozen migration copies must have no writes after the provider's completion receipt."""
    for parent, dirs, files in os.walk(directory, followlinks=False):
        dirs[:] = [name for name in dirs if name not in {'__pycache__','environments','uv-cache'}]
        for name in files:
            path = Path(parent) / name
            if path.is_symlink(): continue  # installed model environments are disposable
            if name.endswith(('-wal','-shm','.lock','.log')): continue
            if path.stat().st_mtime > cutoff: return False
    return True


def main():
    parser = argparse.ArgumentParser(description=__doc__); parser.add_argument('--execute', action='store_true');args=parser.parse_args()
    files = json.loads((ROOT / '.local/shared-data/original-file-verification.json').read_text())
    assert len(files) == 12 and all(not row['failures'] for row in files.values()), 'Published original verification is incomplete'
    live_roots = [BASE / 'FPL' / ('dsh-' + repo) for repo, _ in PRODUCTS]
    targets = [path / 'embedded-core' for path in live_roots]
    # Hold every provider lock throughout audit and cleanup, including published stores.
    locks = []
    try:
        for path in live_roots + [p for repo, _ in PRODUCTS for p in candidates(repo) if (p / 'application').is_dir()]:
            stream = (path / 'application/.service.lock').open('a+b')
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB); locks.append(stream)
        audited, approved, blocked = {}, [], {}
        for repo, module in PRODUCTS:
            identity = 'dsh-' + repo; live = BASE / 'FPL' / identity
            migration = RECOVERY / 'converted' / (identity + '-migration')
            manifest = json.loads((migration / 'snapshots.json').read_text())['app']
            for source in candidates(repo):
                if not source.exists(): continue
                print('Audit', source, flush=True)
                data = {}
                try:
                    if source == migration:
                        receipt = json.loads((source / 'receipt.json').read_text())
                        assert receipt['status'] == 'completed'
                        assert snapshot_unchanged(source / 'source-app', (source / 'receipt.json').stat().st_mtime + 1)
                        assert snapshot_unchanged(source / 'source-core', (source / 'receipt.json').stat().st_mtime + 1)
                        data = {'frozen_provider_snapshot': True}
                    else:
                        proof = command(repo,module+'.cli','storage-verify','--state-root',live,'--storage-original-root',source)
                        assert proof['verified']
                        empty = all(row['before'] == 0 for tables in proof['components'].values() for row in tables.values())
                        if (source / 'embedded-core').exists():
                            core = core_audit(source / 'embedded-core', targets)
                            assert core['covered'] or (empty and core['bootstrap_only']), 'Core has unique content'
                        data = check_originals(source, [manifest])
                        # Browser profiles and empty bootstrap stores belong to retired launchers.
                        if empty:
                            allowed = {'embedded-core','Partitions','Local State','Preferences','Cache','GPUCache','GraphiteDawnCache','GPUPersistentCache','desktop-preferences.json','desktop-cache-version.json','DevToolsActivePort','Local Storage','Session Storage','IndexedDB','Dictionaries','Crashpad'}
                            data['unknown'] = [p for p in data['unknown'] if p.split('/')[0] not in allowed]
                        assert not data['different'] and not data['unknown'], 'Unverified original files'
                    audited[str(source)] = data; approved.append(str(source))
                except Exception as error:
                    blocked[str(source)] = str(error) or type(error).__name__
                    if 'data' in locals(): audited[str(source)] = data
                save('audit.json', {'audited':audited,'approved':approved,'blocked':blocked})
        manifests = [json.loads((RECOVERY / 'converted' / ('dsh-'+repo+'-migration/source-core/product-snapshot.json')).read_text())['files'] for repo,_ in PRODUCTS]
        for source in [BASE/'DSH-FPL/core', RECOVERY/'originals/core', *sorted((RECOVERY/'core-inputs').glob('*')), ROOT/'repos/fpl-core/.runtime/core']:
            print('Audit Core', source, flush=True)
            data = {}
            try:
                core = core_audit(source, targets);assert core['covered'], 'Core records are not covered'
                data = check_originals(source, manifests, core=True)
                assert not data['unknown'] and not data['different'], 'Unverified Core original files'
                audited[str(source)] = data;approved.append(str(source))
            except Exception as error:
                blocked[str(source)] = str(error) or type(error).__name__
                if 'data' in locals():audited[str(source)] = data
            save('audit.json', {'audited':audited,'approved':approved,'blocked':blocked})
        if not args.execute:
            print(json.dumps({'approved':len(approved),'blocked':blocked}));return
        # Copy only receipts, not databases, keys, browser profiles or media.
        for receipt in [*RECOVERY.glob('*.json'), *RECOVERY.glob('converted/*/*.json')]:
            dest = REPORT / 'migration-receipts' / receipt.relative_to(RECOVERY)
            dest.parent.mkdir(parents=True,exist_ok=True,mode=0o700);shutil.copy2(receipt,dest);dest.chmod(0o600)
        before = shutil.disk_usage(BASE).free
        deleted = [];logical = 0
        for name in approved:
            path = Path(name)
            assert path not in live_roots and not any(path in live.parents for live in live_roots)
            size = 0
            for parent, _, names in os.walk(path,followlinks=False):
                for filename in names:
                    item = Path(parent)/filename
                    if not item.is_symlink(): size += item.stat().st_size
            shutil.rmtree(path);logical += size;deleted.append({'path':name,'logical_bytes':size})
            save('cleanup.json',{'deleted':deleted,'logical_bytes':logical,'available_space_change':shutil.disk_usage(BASE).free-before,'blocked':blocked})
            print('Removed', name, flush=True)
    finally:
        for stream in locks:stream.close()


if __name__ == '__main__':
    main()
