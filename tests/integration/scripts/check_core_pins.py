"""Check workshop Core manifests against committed provider metadata without changing checkouts."""
import argparse
import json
import subprocess
from pathlib import Path, PurePosixPath

WORKSHOPS = ('audio-annotation', 'galgame-workshop', 'presentation-workshop',
             'thought-workshop', 'video-editor', 'visual-workshop')


def check(app, core):
    lock = json.loads((app / 'fpl-core.lock.json').read_text())
    revision = lock['revision']
    if len(revision) != 40 or any(c not in '0123456789abcdef' for c in revision):
        raise ValueError(f'{app.name}: Core revision must be a full commit ID')
    if set(lock['packages']) != set(lock['package_paths']):
        raise ValueError(f'{app.name}: package versions and paths differ')
    for name, path in lock['package_paths'].items():
        parts = PurePosixPath(path).parts
        if not path.startswith('packages/js/') or '..' in parts:
            raise ValueError(f'{app.name}: invalid package path {path}')
        content = subprocess.check_output(
            ['git', '-C', str(core), 'show', f'{revision}:{path}/package.json'], text=True)
        metadata = json.loads(content)
        if metadata['name'] != '@fpl/' + name or metadata['version'] != lock['packages'][name]:
            raise ValueError(f'{app.name}: committed package differs for {name}')
    prefix = 'file:../.runtime/core-source/'
    for manifest in (app / 'web/package.json', app / 'desktop/package.json'):
        if not manifest.is_file():
            continue
        data = json.loads(manifest.read_text())
        for section in ('dependencies', 'devDependencies'):
            for name, spec in data.get(section, {}).items():
                if name.startswith('@fpl/') and spec.startswith(prefix):
                    if lock['package_paths'].get(name[5:]) != spec[len(prefix):]:
                        raise ValueError(f'{app.name}: unlocked local Core package {name}')
    # Source-only build tools are needed before any npm package can be installed.
    tools = 'packages/js/runtime/workshop-build/'
    required = {
        tools + name for script, name in (('setup.py', 'install.py'), ('build-web.mjs', 'build-web.mjs'))
        if (app / 'scripts' / script).is_file() and tools in (app / 'scripts' / script).read_text()
    }
    if required:
        entries = subprocess.check_output(
            ['git', '-C', str(core), 'ls-tree', '-r', '--name-only', revision, '--', tools],
            text=True,
        ).splitlines()
        missing = required.difference(entries)
        if missing:
            raise ValueError(f'{app.name}: missing committed Core build tools: {sorted(missing)}')
    return revision


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--repos', type=Path,
                        default=Path(__file__).resolve().parents[3].parent)
    args = parser.parse_args()
    for name in WORKSHOPS:
        revision = check(args.repos / name, args.repos / 'fpl-core')
        print(f'{name}: {revision}')


if __name__ == '__main__':
    main()
