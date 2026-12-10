"""Build an Apple Silicon Core shell; workbench payloads remain on demand."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import subprocess

parser = argparse.ArgumentParser()
parser.add_argument('--catalog', type=Path, required=True)
parser.add_argument('--electron-app', type=Path, required=True)
parser.add_argument('--port', type=int, default=19310)
parser.add_argument('--thought-port', type=int, default=19363)
parser.add_argument('--allow-loopback', action='store_true', help='Isolated test download source only')
parser.add_argument('--dmg', action='store_true')
args = parser.parse_args()
if (platform.system(), platform.machine()) != ('Darwin','arm64'):
    parser.error('Core 桌面候选仅支持 macOS Apple Silicon')
core=Path(__file__).resolve().parents[1]
version=json.loads((core/'desktop/package.json').read_text())['version']
for port in (args.port,args.thought_port):
    if not 1024 <= port <= 65535: parser.error('端口无效')
if args.port == args.thought_port: parser.error('Core 和工坊不能使用相同端口')
catalog=json.loads(args.catalog.read_text())
if catalog.get('protocol') != 1: parser.error('应用目录协议无效')
stage=core/'.runtime/hub-build'/version
if stage.exists(): parser.error('构建目录已存在，请选择新版本或显式归档旧候选')
subprocess.run(['node','scripts/build-hub.mjs'],cwd=core,check=True)
stage.mkdir(parents=True)
def run(*values,**kwargs):
    subprocess.run(list(map(str,values)),check=True,cwd=core,env={**os.environ,'UV_CACHE_DIR':str(core/'.runtime/uv-cache')},**kwargs)
app=stage/'Future Props Lab.app'
shutil.copytree(args.electron_app,app,symlinks=True)
resources=app/'Contents/Resources'
(resources/'default_app.asar').unlink(missing_ok=True)
shutil.copytree(core/'.runtime/hub/app',resources/'app')
(resources/'app/config.json').write_text(json.dumps({'port':args.port,'thoughtPort':args.thought_port,'allowLoopback':args.allow_loopback}))
(resources/'app/catalog.json').write_text(json.dumps(catalog,ensure_ascii=False))
shutil.copytree(core/'web/dist',resources/'web')
interpreter=core/'.runtime/worker-venv/bin/python'
base=Path(subprocess.check_output([interpreter,'-c','import sys; print(sys.base_prefix)'],text=True).strip())
if not (base/'PYTHON.json').exists() and 'cpython-' not in base.name: parser.error('需要 uv 管理的可搬移 Python')
shutil.copytree(base,resources/'python',symlinks=True,ignore=shutil.ignore_patterns('__pycache__','*.pyc','site-packages','tests'))
python=resources/'python/bin/python3'
minor=subprocess.check_output([python,'-c','import sys; print(f"python{sys.version_info.major}.{sys.version_info.minor}")'],text=True).strip()
site=resources/'python/lib'/minor/'site-packages'
wheels=stage/'wheels'
run('uv','build','--wheel','--project',core/'python','--out-dir',wheels)
requirements=stage/'requirements.txt'
with requirements.open('w') as f:run('uv','export','--project',core/'python','--frozen','--no-dev','--no-emit-project','--format','requirements-txt',stdout=f)
run('uv','pip','install','--python',python,'--target',site,'--requirements',requirements,*wheels.glob('*.whl'))
for file in site.glob('*.dist-info/direct_url.json'): file.unlink()
info_path=app/'Contents/Info.plist'
info=plistlib.loads(info_path.read_bytes())
info.update(CFBundleName='Future Props Lab',CFBundleDisplayName='Future Props Lab',CFBundleIdentifier='lab.futureprops.corehub',CFBundleVersion=version,CFBundleShortVersionString=version)
info_path.write_bytes(plistlib.dumps(info))
def fingerprints(directory):
    return {str(p.relative_to(directory)): hashlib.sha256(p.read_bytes()).hexdigest()
            for p in sorted(directory.rglob('*')) if p.is_file()}
(resources/'build-manifest.json').write_text(json.dumps({
    'version':version,'platform':'darwin-arm64','notarized':False,
    'catalog_sha256':hashlib.sha256((resources/'app/catalog.json').read_bytes()).hexdigest(),
    'wheels':fingerprints(wheels),'app':fingerprints(resources/'app'),
    'web':fingerprints(resources/'web'),
    'core_commit':subprocess.check_output(['git','rev-parse','HEAD'],cwd=core,text=True).strip(),
},indent=2))
run('/usr/bin/codesign','--force','--deep','--sign','-',app)
run('/usr/bin/codesign','--verify','--deep','--strict',app)
if args.dmg:run('/usr/bin/hdiutil','create','-volname','Future Props Lab','-srcfolder',app,'-format','UDZO',stage/'Future Props Lab.dmg')
print(json.dumps({'application':str(app),'version':version,'notarized':False}))
