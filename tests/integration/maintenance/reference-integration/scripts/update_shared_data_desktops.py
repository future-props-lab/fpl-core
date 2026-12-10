"""Refresh local desktop candidates without replacing their verified UI or dependencies."""
import hashlib
import json
import shutil
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PRODUCTS = [('visual-workshop','fpl_visual'),('video-editor','fpl_video'),
            ('presentation-workshop','fpl_presentation'),('thought-workshop','fpl_thought'),
            ('galgame-workshop','fpl_galgame'),('audio-annotation','fpl_annotation')]


def main():
    for repo, module in PRODUCTS:
        product = ROOT / "repos" / repo
        version = json.loads((product / 'desktop/package.json').read_text())['version']
        stage = product / '.runtime/desktop' / version
        backup = stage.with_name(version + '-before-shared-data')
        if not backup.exists():
            stage.rename(backup)
            subprocess.run(['/bin/cp', '-cRp', str(backup), str(stage)], check=True)
        application, = stage.glob('*.app')
        resources = application / 'Contents/Resources'
        site, = (resources / 'python/lib').glob('python*/site-packages')
        copies = [(product / 'maintenance/reference-python' / module / name, site / module / name)
                  for name in ['cli.py', 'gateway.py', 'storage_location.py']]
        runtime = ROOT / 'repos/fpl-core/packages/js/runtime/desktop'
        copies += [(source, resources / 'app/runtime' / source.name)
                   for source in runtime.iterdir() if source.is_file()]
        # Also refresh the source desktop dependency's installed package files.
        dependency = product / 'desktop/node_modules/@fpl/desktop-runtime'
        copies += [(source, dependency / source.name)
                   for source in runtime.iterdir() if source.is_file()]
        proof = {}
        for source, target in copies:
            if not target.exists() or not source.samefile(target):
                shutil.copy2(source, target)
            proof[str(target.relative_to(product))] = hashlib.sha256(target.read_bytes()).hexdigest()
        # Python bytecode must not keep the previous entrypoint after a fast update.
        for name in ['cli', 'gateway', 'storage_location']:
            for cached in (site / module / '__pycache__').glob(name + '.*.pyc'):
                cached.unlink()
        manifest = resources / 'shared-data-update.json'
        manifest.write_text(json.dumps({'base':str(backup), 'files':proof}, indent=2))
        subprocess.run(['/usr/bin/codesign','--force','--deep','--sign','-',str(application)], check=True, capture_output=True)
        subprocess.run(['/usr/bin/codesign','--verify','--deep','--strict',str(application)], check=True, capture_output=True)
        print(repo, 'updated and signature verified', flush=True)


if __name__ == '__main__':
    main()
