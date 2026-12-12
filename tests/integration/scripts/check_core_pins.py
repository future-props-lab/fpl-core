"""Check workshop Core manifests against committed provider metadata without changing checkouts."""
import argparse
import json
import subprocess
from pathlib import Path, PurePosixPath

WORKSHOPS = ('audio-annotation', 'galgame-workshop', 'presentation-workshop',
             'thought-workshop', 'video-editor', 'visual-workshop')
GENERATOR_SOURCE = 'packages/js/runtime/workshop-build/native_tools.py'
GENERATOR_COPY = 'scripts/generate-native-tools.py'
CONNECTOR = '@dsh-plugin-fpl/dsh-core'


def read_lock(app):
    lock = json.loads((app / 'fpl-core.lock.json').read_text())
    revision = lock['revision']
    if len(revision) != 40 or any(c not in '0123456789abcdef' for c in revision):
        raise ValueError(f'{app.name}: Core revision must be a full commit ID')
    return lock


def pinned_generator(core, revision):
    return subprocess.check_output(
        ['git', '-C', str(core), 'show', f'{revision}:{GENERATOR_SOURCE}'])


def check_connector(app, core, revision):
    manifest = app / 'package.json'
    if not manifest.is_file() and app.name not in WORKSHOPS:
        return
    consumer = json.loads(manifest.read_text())
    for section in ('dependencies', 'devDependencies', 'peerDependencies', 'optionalDependencies'):
        spec = consumer.get(section, {}).get(CONNECTOR, '')
        if spec.startswith(('file:', 'link:', 'workspace:')):
            raise ValueError(f'{app.name}: local DSH dependency in publishable metadata')
    if not consumer.get('peerDependencies', {}).get(CONNECTOR):
        if app.name in WORKSHOPS:
            raise ValueError(f'{app.name}: missing DSH Core peer')
        return
    provider = json.loads(subprocess.check_output(
        ['git', '-C', str(core), 'show', f'{revision}:package.json'], text=True))
    entry = provider.get('exports', {}).get('./dsh-runtime')
    if (provider.get('name') != CONNECTOR or not isinstance(entry, str)
            or not entry.startswith('./') or '..' in PurePosixPath(entry).parts
            or not any(PurePosixPath(entry).is_relative_to(path)
                       for path in provider.get('files', []))):
        raise ValueError(f'{app.name}: missing exported DSH runtime in pinned Core')
    tracked = subprocess.check_output(
        ['git', '-C', str(core), 'ls-tree', '-r', '--name-only', revision, '--', entry[2:]],
        text=True).strip()
    if tracked != entry[2:]:
        raise ValueError(f'{app.name}: DSH runtime is not present in pinned source')


def check(app, core):
    lock = read_lock(app)
    revision = lock['revision']
    check_connector(app, core, revision)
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
    generator = app / GENERATOR_COPY
    if (app / 'native-tools.config.json').is_file() or generator.exists():
        if (generator.is_symlink() or not generator.is_file()
                or generator.parent.is_symlink() or generator.read_bytes() != pinned_generator(core, revision)):
            raise ValueError(f'{app.name}: generator differs from pinned Core, run sync_native_tools.py')
    return revision


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    suite = Path(__file__).resolve().parents[1]
    default = suite / "repos" if (suite / "repos").is_dir() else suite.parents[2]
    parser.add_argument('--repos', type=Path, default=default)
    args = parser.parse_args()
    for name in WORKSHOPS:
        revision = check(args.repos / name, args.repos / 'fpl-core')
        print(f'{name}: {revision}')


if __name__ == '__main__':
    main()
