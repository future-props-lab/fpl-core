"""Build six independent Go payload candidates from exact committed sources."""
import argparse,json,os,platform,runpy,shutil,uuid
from pathlib import Path
from go_sources import snapshot_go_sources
ROOT=Path(__file__).resolve().parents[1]
COMMANDS={'visual-workshop':'fpl-visual','video-editor':'fpl-video','presentation-workshop':'fpl-presentation','thought-workshop':'fpl-thought','galgame-workshop':'fpl-galgame','audio-annotation':'fpl-annotation'}
def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--application',action='append',choices=list(COMMANDS))
    parser.add_argument('--stage-connectors',action='store_true')
    parser.add_argument('--web-input-root',type=Path)
    parser.add_argument('--source-revisions-file',type=Path)
    parser.add_argument('--media-tool-directory',type=Path,required=True)
    args=parser.parse_args()
    if platform.system()!='Darwin': raise ValueError('Native candidates currently target macOS')
    if not args.media_tool_directory.is_absolute(): raise ValueError('Media tools require an explicit absolute directory')
    build=ROOT/'.runtime/native-service-builds'/str(uuid.uuid4());build.mkdir(parents=True)
    fixed=json.loads(args.source_revisions_file.read_text()) if args.source_revisions_file else None
    revisions=snapshot_go_sources(ROOT,build/'source',fixed)
    core=build/'source/fpl-core'; helper=core/'scripts/package-native.py'
    if not helper.is_file(): raise ValueError('The selected Core revision predates the current native architecture; commit reviewed source before packaging')
    package=runpy.run_path(str(helper))['build_application']
    env={'GOTOOLCHAIN':'local','GOPROXY':'off','GOMODCACHE':str(ROOT/'.runtime/go-mod-cache'),'GOCACHE':str(ROOT/'.runtime/go-build-cache'),'FPL_GO':str(ROOT/'.runtime/toolchains/go1.27.4/go/bin/go')}
    os.environ['FPL_GO']=env['FPL_GO'];receipts=[]
    target='darwin-'+('arm64' if platform.machine()=='arm64' else 'x64')
    for app in args.application or COMMANDS:
        repo=ROOT/'repos'/app
        web=(args.web_input_root/app if args.web_input_root else repo)/'.runtime/web'
        manifest=package(core,build/'source'/app,web,repo/'.runtime/native-service-package'/target,revisions,args.media_tool_directory,env)
        data=json.loads(manifest.read_text())
        if data['byte_size']>128<<20 or data['expanded_size']>512<<20:raise ValueError('Native payload exceeds installer bounds')
        if args.stage_connectors:
            destination=repo/'src/runtime';destination.mkdir(parents=True,exist_ok=True)
            for name in ['service.json','service.zip']:shutil.copy2(manifest.parent/name,destination/name)
        receipts.append({'application':app,'runtime':'go','platform':target,'manifest':str(manifest),'sha256':data['sha256'],'source_revisions':revisions,'web_input_sha256':data['web_input_sha256']})
    output=ROOT/'.runtime/plugin-builds/native-services.json';output.parent.mkdir(parents=True,exist_ok=True);output.write_text(json.dumps(receipts,indent=2)+'\n')
    print(json.dumps({'built':len(receipts),'receipt':str(output),'installed':False}))
if __name__=='__main__':main()
