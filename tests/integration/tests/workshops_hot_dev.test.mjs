import {products} from '../scripts/dev-workshops.mjs';
import {workspaceRoot as workspace} from '../scripts/browser-dependencies.mjs';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
const {applySavedDevelopmentUpdate,trustedDevelopmentRequest,developmentProxy}=await import(pathToFileURL(resolve(workspace,'repos/visual-workshop/scripts/source-development.mjs')).href);

test('six declared product ports stay unique and separate from production defaults',()=>{
 assert.equal(products.length,6);assert.equal(new Set(products.flatMap(p=>[p.backendPort,p.webPort])).size,12);
 assert.deepEqual(products.map(p=>p.webPort),[19760,19761,19762,19763,19764,19765]);
 assert(products.every(p=>p.backendPort>19000));
});
test('the actual source updater never stops on compile failure or activates after a refused stop',async()=>{
 const calls=[];
 await assert.rejects(applySavedDevelopmentUpdate({build:async()=>{throw Error('compile failed')},stop:async()=>calls.push('stop'),resume:async()=>calls.push('resume'),activate:async()=>calls.push('activate')}),/compile failed/);
 assert.deepEqual(calls,[]);
 await assert.rejects(applySavedDevelopmentUpdate({build:async()=>{calls.push('build');return 'candidate'},stop:async()=>{calls.push('stop');throw Error('tasks running')},resume:async()=>calls.push('resume'),activate:async()=>calls.push('activate')}),/tasks running/);
 assert.deepEqual(calls,['build','stop','resume']);
 calls.length=0;
 await assert.rejects(applySavedDevelopmentUpdate({build:async()=>{},stop:async()=>({running:true}),resume:async()=>calls.push('resume'),activate:async()=>calls.push('activate')}),/停止结果尚未确认/);
 assert.deepEqual(calls,['resume']);
});
test('the actual development origin gate rejects foreign hosts, origins and cross-site requests',()=>{
 const origin='http://127.0.0.1:19764';
 assert(trustedDevelopmentRequest({headers:{host:'127.0.0.1:19764'}},origin));
 assert(trustedDevelopmentRequest({headers:{host:'127.0.0.1:19764',origin}},origin));
 for(const headers of [{host:'evil.example'},{host:'127.0.0.1:19764',origin:'https://evil.example'},{host:'127.0.0.1:19764','sec-fetch-site':'cross-site'}])assert(!trustedDevelopmentRequest({headers},origin));
});
test('the actual frontend proxy preserves logins and redirects, including 303 and external URLs',async()=>{
 let backendOrigin;
 const backend=createServer((req,res)=>{
  if(req.url==='/v1/origin'){res.end(req.headers.origin);return;}
  if(req.url.startsWith('/v1/cookie')||req.url.startsWith('/__desktop/login')){res.end(req.headers.cookie||'');return;}
  const location=req.url==='/v1/external'?'https://example.com/docs':backendOrigin+'/core/model-service?tab=models#settings';
  res.writeHead(303,{Location:location});res.end();
 });
 await new Promise(resolve=>backend.listen(0,'127.0.0.1',resolve));
 backendOrigin='http://127.0.0.1:'+backend.address().port;
 let frontend;
 try{
  const require=createRequire(resolve(workspace,'repos/fpl-core/web/package.json'));
  const {createServer:createVite}=await import(pathToFileURL(require.resolve('vite')).href);
  const proxy=developmentProxy(backendOrigin,'http://127.0.0.1:19760');
  assert.equal(proxy.ws,false,'source update path must not adopt the obsolete websocket proxy');
  frontend=await createVite({configFile:false,server:{host:'127.0.0.1',port:0,proxy:{'/v1':proxy,'/__desktop':proxy}}});
  await frontend.listen();const base='http://127.0.0.1:'+frontend.httpServer.address().port;
  const response=await fetch(base+'/v1/app/core?target=models',{redirect:'manual'});
  assert.equal(response.status,303);assert.equal(response.headers.get('location'),'http://127.0.0.1:19760/core/model-service?tab=models#settings');
  assert.equal((await fetch(base+'/v1/external',{redirect:'manual'})).headers.get('location'),'https://example.com/docs');
  assert.equal(await (await fetch(base+'/v1/origin',{headers:{Origin:'http://127.0.0.1:19760'}})).text(),backendOrigin);
  for(const cookie of ['product_session=renewed','other=value; product_session=expired']){
   assert.equal(await (await fetch(base+'/v1/cookie',{headers:{Cookie:cookie}})).text(),cookie);
  }
  assert.equal(await (await fetch(base+'/__desktop/login?state=handoff')).text(),'');
 }finally{await frontend?.close();await new Promise(resolve=>backend.close(resolve));}
});
