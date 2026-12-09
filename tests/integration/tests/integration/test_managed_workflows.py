"""Preserve independent-workflows acceptance: per-app Core, exports, ASR and peer handoff."""
import os,subprocess
from pathlib import Path
import pytest
ROOT=Path(os.environ.get('FPL_WORKSPACE',Path(__file__).resolve().parents[2]))
if not (ROOT/'repos/fpl-core').exists():ROOT=Path(__file__).resolve().parents[6]

@pytest.mark.twp('independent-workflows.all')
def test_independent_workflows(twp_evidence):
 out=ROOT/'.local/library-relocation/workflow-regression';out.mkdir(parents=True,exist_ok=True)
 go=ROOT/'.runtime/toolchains/go1.27.4/go/bin/go';env={**os.environ,'GOPROXY':'off','GOTOOLCHAIN':'local','GOMODCACHE':str(ROOT/'.runtime/go-mod-cache'),'GOCACHE':str(ROOT/'.runtime/go-build-cache')}
 commands=[
  ('account-isolation-and-unknown-model-task',ROOT/'repos/fpl-core',[str(go),'test','./embedded','-count=1']),
  ('video-export-and-owned-result-publication',ROOT/'repos/video-editor',[str(go),'test','./internal/exporting','./internal/segmenthandoff','-count=1']),
  ('signed-cross-workshop-handoff-no-status-replay',ROOT/'repos/visual-workshop',[str(go),'test','./internal/httpapi','-run','TestSegmentHTTP','-count=1']),
  ('ASR-single-submit-and-unknown-result',ROOT/'repos/audio-annotation',[str(ROOT/'repos/audio-annotation/.runtime/venv/bin/python'),'-m','pytest','tests/upstream/test_annotation_transcribe_ports.py','tests/test_desktop_migration.py','-q']),
  ('galgame-account-resource-roundtrip',ROOT/'repos/galgame-workshop',[str(ROOT/'repos/galgame-workshop/.runtime/venv/bin/python'),'-m','pytest','tests/test_desktop_migration.py','-q'])]
 for name,cwd,args in commands:
  log=out/(name+'.log')
  with log.open('w') as stream:r=subprocess.run(args,cwd=cwd,env=env,stdout=stream,stderr=subprocess.STDOUT,timeout=600)
  twp_evidence.step(name,'提供方公共接口与隔离数据；模型/ASR 提供方为可控测试夹具，不调用真实模型。');twp_evidence.attach(log,mime='text/plain')
  assert r.returncode==0,log.read_text()[-5000:]
