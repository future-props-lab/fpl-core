"""Retained acceptance IDs, migrated from the retired Hub to application-owned Core."""
import json,os,subprocess
from pathlib import Path
import pytest
ROOT=Path(os.environ.get('FPL_WORKSPACE',Path(__file__).resolve().parents[2]))
if not (ROOT/'repos/fpl-core').exists():
 ROOT=Path(__file__).resolve().parents[6]
OUT=ROOT/'.local/library-relocation/retirement-regression'

def invoke(name,cwd,args,evidence,env=None,timeout=300):
 OUT.mkdir(parents=True,exist_ok=True);log=OUT/(name+'.log')
 with log.open('w') as f:r=subprocess.run(args,cwd=cwd,env={**os.environ,**(env or {})},stdout=f,stderr=subprocess.STDOUT,timeout=timeout)
 if evidence:evidence.step(name,'隔离状态；无真实模型、用户数据或独立 Core 进程。');evidence.attach(log,mime='text/plain')
 assert r.returncode==0,log.read_text()[-5000:]

def evidence_for(request):
 try:return request.getfixturevalue('twp_evidence')
 except pytest.FixtureLookupError:return None

@pytest.mark.twp('unified-hub.lifecycle')
def test_core_hub_lifecycle(request):
 evidence=evidence_for(request)
 invoke('actual-packed-dsh-application-lifecycle',ROOT,['node','repos/fpl-core/tests/integration/scripts/verify-embedded-dsh.mjs'],evidence)
 report=json.loads((ROOT/'.local/library-relocation/embedded-harness/report.json').read_text());assert report['passed'] and report['standaloneCoreRegistered'] is False
 assert {c['app'] for c in report['calls']}=={'visual-workshop','video-editor','presentation-workshop','thought-workshop','galgame-workshop','audio-annotation'}
 if evidence:evidence.attach(ROOT/'.local/library-relocation/embedded-harness/report.json',mime='application/json')

@pytest.mark.twp('unified-hub.safety')
def test_core_hub_safety(request):
 evidence=evidence_for(request);go=ROOT/'.runtime/toolchains/go1.27.4/go/bin/go';env={'GOPROXY':'off','GOTOOLCHAIN':'local','GOMODCACHE':str(ROOT/'.runtime/go-mod-cache'),'GOCACHE':str(ROOT/'.runtime/go-build-cache')}
 invoke('provider-save-gates-and-unknown-task-restart',ROOT/'repos/fpl-core',[str(go),'test','./apphost','./embedded','-count=1'],evidence,env,600)
 invoke('local-artifacts-cancellation-tamper-and-download',ROOT/'repos/fpl-core',['node','--test','tests/embedded-dsh-runtime.test.mjs','tests/app-distribution.test.mjs'],evidence)
