"""Build one independent Go application payload with its declared private engines."""
from __future__ import annotations
import argparse,hashlib,json,os,platform,shutil,subprocess,tempfile,zipfile
from pathlib import Path
CORE=Path(__file__).resolve().parents[1]
COMMANDS={'visual-workshop':'fpl-visual','video-editor':'fpl-video','presentation-workshop':'fpl-presentation','thought-workshop':'fpl-thought','galgame-workshop':'fpl-galgame','audio-annotation':'fpl-annotation'}

def tree(source,prefix,files):
    if not source.is_dir():raise ValueError('Missing package input: '+str(source))
    for path in sorted(source.rglob('*')):
        relative=path.relative_to(source)
        if any(part in {'.git','.venv','node_modules','__pycache__','.runtime','.local'} for part in relative.parts):continue
        if path.is_symlink():raise ValueError('Payload refuses symlinks: '+str(path))
        if path.is_file() and path.suffix not in {'.pyc','.pyo'}:files[prefix+'/'+relative.as_posix()]=path.read_bytes()

def revision(repo):
    if subprocess.check_output(['git','status','--porcelain','--untracked-files=all'],cwd=repo,text=True).strip():raise ValueError('Commit the reviewed source before creating a production payload: '+str(repo))
    return subprocess.check_output(['git','rev-parse','HEAD'],cwd=repo,text=True).strip()

def build_application(core, app, web, output, revisions, media_tools, environment=None):
    name=app.name
    if name not in COMMANDS: raise ValueError('Unsupported workshop')
    pkg=json.loads((app/'package.json').read_text())
    if not (web/'index.html').is_file():raise ValueError('Build the application frontend first')
    output.mkdir(parents=True,exist_ok=True)
    go=os.environ.get('FPL_GO') or shutil.which('go')
    if not go:raise ValueError('Go toolchain is required')
    with tempfile.TemporaryDirectory(prefix='native-build-',dir=output) as tmp:
        build=Path(tmp);work=build/'go.work'
        toolversion=next(line for line in (core/'go.mod').read_text().splitlines() if line.startswith('go '))
        toolkit=next(line.strip() for line in (core/'go.mod').read_text().splitlines() if line.strip().startswith('github.com/future-props-lab/fpl-core/packages/go/toolkit '))
        work.write_text(toolversion+'\nuse (\n'+str(core)+'\n'+str(core/'packages/go/toolkit')+'\n'+str(app)+'\n)\nreplace github.com/future-props-lab/fpl-core v0.6.0 => '+str(core)+'\nreplace '+toolkit+' => '+str(core/'packages/go/toolkit')+'\n')
        binary=build/COMMANDS[name]
        subprocess.run([go,'build','-trimpath','-buildvcs=false','-o',str(binary),'./cmd/'+COMMANDS[name]],cwd=app,env={**os.environ,**(environment or {}),'GOWORK':str(work)},check=True)
        files={'bin/'+COMMANDS[name]:binary.read_bytes()};tree(web,'web',files)
        webhash=hashlib.sha256()
        for path,body in sorted(files.items()):
            if path.startswith('web/'):webhash.update(path.encode()+b'\0'+hashlib.sha256(body).digest())
        engines=[]
        selected=[('agent',core/'engines/agent'),('media',core/'engines/media')]
        if name=='video-editor':selected.append(('video',app/'engines/video'))
        if name=='presentation-workshop':selected.append(('presentation',app/'engines/presentation'))
        if name=='galgame-workshop':selected.append(('galgame',app/'engines/rendering'))
        for kind,source in selected:
            for item in ['engine.py','pyproject.toml','uv.lock']:
                if not (source/item).is_file():raise ValueError('Missing declared engine: '+str(source/item))
            tree(source,'engines/'+kind,files)
            engine={'kind':kind,'directory':'engines/'+kind,'script':'engine.py','python':'3.13.15'}
            if kind=='video':
                for field,item in [('export_script','export_engine.py'),('media_script','media_engine.py')]:
                    if (source/item).is_file():engine[field]=item
            engines.append(engine)
        media=build/'media'
        subprocess.run(['python3',str(core/'scripts/bundle-media.py'),str(media/'bin'),'--tool-directory',str(media_tools.resolve())],check=True)
        tree(media,'media',files)
        archive=output/'service.zip'
        with zipfile.ZipFile(archive,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=6) as bundle:
            for path,body in sorted(files.items()):
                entry=zipfile.ZipInfo(path,date_time=(2020,1,1,0,0,0));entry.compress_type=zipfile.ZIP_DEFLATED
                executable=path=='bin/'+COMMANDS[name] or path in {'media/bin/ffmpeg','media/bin/ffprobe'}
                entry.external_attr=(0o100700 if executable else 0o100600)<<16;bundle.writestr(entry,body)
        manifest={'protocol':2,'runtime':'go','id':'dsh-'+name,'name':pkg.get('description',name),'port':{'visual-workshop':9361,'video-editor':9362,'presentation-workshop':9364,'thought-workshop':9363,'galgame-workshop':9365,'audio-annotation':9366}[name],'version':pkg['version'],'package':pkg['name'],'platforms':['darwin-'+('arm64' if platform.machine()=='arm64' else 'x64')],'executable':'bin/'+COMMANDS[name],'web_root':'web','web_input_sha256':webhash.hexdigest(),'source_revisions':revisions,'engines':engines,'media':{'directory':'media/bin','tools':['ffmpeg','ffprobe']},'payload':'service.zip','sha256':hashlib.sha256(archive.read_bytes()).hexdigest(),'byte_size':archive.stat().st_size,'expanded_size':sum(map(len,files.values())),'files':{path:hashlib.sha256(body).hexdigest() for path,body in sorted(files.items())}}
        (output/'service.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n')
    return output/'service.json'

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--application-root',type=Path,required=True)
    p.add_argument('--media-tool-directory',type=Path,required=True)
    args=p.parse_args(); app=args.application_root.resolve()
    if platform.system()!='Darwin': raise ValueError('Native payloads currently target macOS')
    revisions={'fpl-core':revision(CORE),app.name:revision(app)}
    manifest=build_application(CORE,app,app/'.runtime/web',app/'.runtime/service-package',revisions,args.media_tool_directory)
    print(manifest.parent)
if __name__=='__main__':main()
