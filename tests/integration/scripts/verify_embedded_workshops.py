"""Verify six working-source Go applications in new isolated roots, without paid APIs."""
from __future__ import annotations
import argparse,http.cookiejar,json,os,socket,subprocess,time,urllib.error,urllib.parse,urllib.request,uuid
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
COMMANDS={'visual-workshop':'fpl-visual','video-editor':'fpl-video','presentation-workshop':'fpl-presentation','thought-workshop':'fpl-thought','galgame-workshop':'fpl-galgame','audio-annotation':'fpl-annotation'}

def verify(selected):
    directory=ROOT/'.local/embedded-workshops'/str(uuid.uuid4());directory.mkdir(parents=True)
    env={**os.environ,'GOTOOLCHAIN':'local','GOPROXY':'off','GOCACHE':str(ROOT/'.runtime/go-build-cache'),'GOMODCACHE':str(ROOT/'.runtime/go-mod-cache')}
    env.update({'FPL_MEDIA_ENGINE_PYTHON':str(ROOT/'repos/visual-workshop/.runtime/venv/bin/python'),'FPL_MEDIA_ENGINE_SCRIPT':str(ROOT/'repos/fpl-core/engines/media/engine.py'),'FPL_MEDIA_ENGINE_TOOL_DIRECTORY':'/opt/homebrew/Cellar/ffmpeg/9.0.2/bin'})
    go=os.environ.get('FPL_GO') or str(ROOT/'.runtime/toolchains/go1.27.4/go/bin/go')
    receipts=[]
    for app in selected:
        binary=directory/COMMANDS[app];data=directory/app;repo=ROOT/'repos'/app
        subprocess.run([go,'build','-o',str(binary),'./cmd/'+COMMANDS[app]],cwd=repo,env=env,check=True,capture_output=True)
        with socket.socket() as listener:listener.bind(('127.0.0.1',0));port=listener.getsockname()[1]
        origin=f'http://127.0.0.1:{port}';jar=http.cookiejar.CookieJar();opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        def cli(*args):
            result=subprocess.run([str(binary),*args,'--data-root',str(data)],env=env,capture_output=True,text=True,timeout=45)
            if result.returncode:raise RuntimeError(result.stderr+'\n'+(data/'go-service.log').read_text() if (data/'go-service.log').exists() else result.stderr)
            return result
        def request(path,method='GET',body=None,media='application/json'):
            headers={'Origin':origin,'Content-Type':media}
            csrf=next((c.value for c in jar if c.name.endswith('_csrf')),'')
            if csrf:headers['X-CSRF-Token']=csrf
            payload=json.dumps(body).encode() if body is not None and not isinstance(body,bytes) else body
            try:
                with opener.open(urllib.request.Request(origin+path,data=payload,method=method,headers=headers),timeout=20) as response:
                    raw=response.read();return json.loads(raw) if response.headers.get('Content-Type','').startswith('application/json') else raw
            except urllib.error.HTTPError as error:raise AssertionError(f'{app} {method} {path}: {error.code} {error.read().decode()}') from error
        cli('init','--port',str(port));started=False
        try:
            cli('start','--port',str(port),'--web-root',str(repo/'.runtime/web'));started=True
            health=request('/health');assert 'embedded-core' in health['capabilities'],health
            # Unauthenticated state is denied before the explicit local login action.
            try:request('/v1/auth/me');raise AssertionError('unauthenticated access accepted')
            except AssertionError as error:assert '401' in str(error),str(error)
            login=request('/v1/app/login','POST',{});state=urllib.parse.parse_qs(urllib.parse.urlsplit(login['url']).query)['state'][0]
            request('/v1/app/local-session','POST',{'state':state})
            account=request('/v1/auth/me');request('/v1/core/identity/me');request('/v1/app/file-projects');request('/v1/core/model-providers')
            page=request('/apps/'+app);assert b'<html' in page.lower()
            boundary='fpl-'+uuid.uuid4().hex;content=('isolated '+app).encode()
            multipart=(f'--{boundary}\r\nContent-Disposition: form-data; name="upload"; filename="proof.txt"\r\nContent-Type: text/plain\r\n\r\n'.encode()+content+f'\r\n--{boundary}--\r\n'.encode())
            uploaded=request('/v1/files','POST',multipart,'multipart/form-data; boundary='+boundary)
            file_id=uploaded['id'];assert request('/v1/files/'+file_id+'/content')==content
            cli('stop');started=False
            cli('start','--port',str(port),'--web-root',str(repo/'.runtime/web'));started=True
            assert request('/v1/auth/me')==account
            assert request('/v1/files/'+file_id+'/content')==content
            receipts.append({'application':app,'embedded_core':True,'login':True,'project_browser':True,'file_upload':True,'restart_preserves_identity_and_file':True})
            print(app+' passed',flush=True)
        finally:
            if started:cli('stop')
    report=directory/'report.json';report.write_text(json.dumps({'source':'working tree','paid_model_calls':0,'applications':receipts},ensure_ascii=False,indent=2)+'\n');print(report)
    return report

def main():
    parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--application',choices=list(COMMANDS),action='append');args=parser.parse_args();verify(args.application or list(COMMANDS))
if __name__=='__main__':main()
