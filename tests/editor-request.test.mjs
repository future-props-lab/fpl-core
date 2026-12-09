import test from 'node:test';
import assert from 'node:assert/strict';
import {registerEditorRequests,withEditorRequest} from '../packages/js/design/editor-session/src/editorRequest.ts';
import {bindEditorSessionIdentity} from '../packages/js/design/editor-session/src/sessionIdentity.ts';
globalThis.window=new EventTarget();
test('request adapter registers before binding headers and releases after success or transport failure',async()=>{
 let begin=0,end=0;let unbind;
 const unregister=registerEditorRequests('app',async()=>{begin++;unbind=bindEditorSessionIdentity('app','fresh');return()=>end++;});
 try {
  await withEditorRequest('app',new Request('http://local/v1/projects',{method:'POST',headers:{'X-FPL-Editor-Session':'old'}}),async request=>{assert.equal(request.headers.get('X-FPL-Editor-Session'),'fresh');assert.equal(end,0);return new Response();});
  await assert.rejects(withEditorRequest('app',new Request('http://local/v1/projects',{method:'POST'}),async()=>{throw Error('lost');}),/lost/);
  assert.equal(begin,2);assert.equal(end,2);
  for(const path of ['/v1/app/editor-session','/v1/app/local-session','/v1/core/auth/login'])await withEditorRequest('app',new Request('http://local'+path,{method:'POST'}),async()=>new Response());
  await withEditorRequest('app',new Request('http://local/v1/projects'),async()=>new Response());assert.equal(begin,2);
 }finally{unregister();unbind?.();}
});
test('failed registration releases other scopes and never sends the request',async()=>{
 let sent=0,release=0;
 const one=registerEditorRequests('app',async()=>()=>release++),two=registerEditorRequests('app',async()=>{throw Error('closed');});
 try{await assert.rejects(withEditorRequest('app',new Request('http://local/v1/projects',{method:'POST'}),async()=>{sent++;return new Response();}),/closed/);assert.equal(sent,0);assert.equal(release,1);}finally{one();two();}
});
