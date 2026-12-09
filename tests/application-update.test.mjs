import test from 'node:test';
import assert from 'node:assert/strict';
import {applicationBuild,applicationBuildFingerprint} from '../packages/js/design/editor-session/build.mjs';
import {readApplicationVersion,observeApplicationVersion} from '../packages/js/design/editor-session/src/applicationUpdates.ts';
const html=(id,build)=>`<html><head><meta name="fpl-application-id" content="${id}"><meta name="fpl-application-build" content="${build}"></head></html>`;
const turn=()=>new Promise(resolve=>setImmediate(resolve));
test('bundle metadata changes with content, is stable across ordering, and validates its application',()=>{
 const bundle={'index.html':{type:'asset',fileName:'index.html',source:'<html><head></head></html>'},'app.js':{type:'chunk',fileName:'app.js',code:'version one'}};
 const token=applicationBuildFingerprint(bundle);assert.equal(token,applicationBuildFingerprint(Object.fromEntries(Object.entries(bundle).reverse())));
 applicationBuild({application:'app'}).generateBundle.handler({},bundle);
 assert.deepEqual(readApplicationVersion(bundle['index.html'].source),{application:'app',build:token});
 assert.equal(applicationBuildFingerprint(bundle),token);
 bundle['app.js'].code='version two';assert.notEqual(applicationBuildFingerprint(bundle),token);
 assert.throws(()=>applicationBuild({application:'unsafe"value'}),/Invalid/);
});
test('version polling ignores other apps, disconnection and unchanged content, and notifies on a new build',async()=>{
 const target=new EventTarget();let value=html('app','one'),changed=0;
 const stop=observeApplicationVersion({application:'app',loaded:{application:'app',build:'one'},fetchHtml:async()=>{if(value instanceof Error)throw value;return value;},changed:()=>changed++,target});
 try{
  await turn();assert.equal(changed,0);
  for(value of [html('other','two'),new Error('offline'),html('app','one')]){target.dispatchEvent(new Event('focus'));await turn();assert.equal(changed,0);}
  value=html('app','two');target.dispatchEvent(new Event('focus'));await turn();assert.equal(changed,1);
 }finally{stop();}
});
test('overlapping checks coalesce and disposed watchers never publish a delayed response',async()=>{
 const target=new EventTarget();let resolve,checks=0,changed=0;
 const pending=new Promise(r=>resolve=r);
 const stop=observeApplicationVersion({application:'app',loaded:{application:'app',build:'one'},fetchHtml:()=>{checks++;return pending;},changed:()=>changed++,target});
 target.dispatchEvent(new Event('focus'));assert.equal(checks,1);stop();resolve(html('app','two'));await turn();assert.equal(changed,0);
});
