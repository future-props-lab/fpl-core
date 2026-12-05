import {test} from 'node:test';
import assert from 'node:assert/strict';
import {products,trustedRequest,developmentSessionCookies,sourceImports,developmentProxy,restartDevelopmentBackend} from '../scripts/dev-workshops.mjs';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
test('six product ports are unique and separate from production defaults',()=>{
 assert.equal(products.length,6);assert.equal(new Set(products.flatMap(p=>[p.backendPort,p.webPort])).size,12);
 assert(products.every(p=>p.backendPort>19000&&p.webPort>19000));
});
test('a crashed backend recovers without probing a dead status endpoint',async()=>{
 const calls=[];
 assert(await restartDevelopmentBackend({backend:{exitCode:1,signalCode:null},
  idle:async()=>{throw Error('dead endpoint must not be probed');},
  stop:async()=>calls.push('stop'),launch:async()=>calls.push('launch')}));
 assert.deepEqual(calls,['stop','launch']);
});
test('running tasks and unavailable status never cause a backend stop',async()=>{
 const backend={exitCode:null,signalCode:null};let stopped=false;
 const operations={backend,stop:async()=>{stopped=true;},launch:async()=>{throw Error('must not launch');}};
 assert.equal(await restartDevelopmentBackend({...operations,idle:async()=>false}),false);
 await assert.rejects(restartDevelopmentBackend({...operations,idle:async()=>{throw Error('unavailable');}}),/unavailable/);
 assert.equal(stopped,false);
});
test('development proxy rejects foreign hosts and browser origins',()=>{
 const origin='http://127.0.0.1:19764';
 assert(trustedRequest({headers:{host:'127.0.0.1:19764'}},origin));
 assert(trustedRequest({headers:{host:'127.0.0.1:19764',origin}},origin));
 for(const headers of [{host:'evil.example'},{host:'127.0.0.1:19764',origin:'https://evil.example'},{host:'127.0.0.1:19764','sec-fetch-site':'cross-site'}])assert(!trustedRequest({headers},origin));
});
test('launch cookies never overwrite a browser login or enter the login handoff',()=>{
 const cookies=['product_session=launch; Path=/; HttpOnly; SameSite=Strict','product_csrf=launch; Path=/'];
 const request={url:'/core/',headers:{accept:'text/html'}};
 assert.deepEqual(developmentSessionCookies(request,cookies),cookies);
 for(const value of ['product_session=renewed','other=value; product_session=expired']){
  assert.deepEqual(developmentSessionCookies({...request,headers:{...request.headers,cookie:value}},cookies),[]);
 }
 assert.deepEqual(developmentSessionCookies({...request,headers:{...request.headers,cookie:'other=value'}},cookies),cookies);
 for(const url of ['/__desktop/login?state=handoff','/v1/app/login','/core-assets/file.svg']){
  assert.deepEqual(developmentSessionCookies({...request,url},cookies),[]);
 }
 assert.deepEqual(developmentSessionCookies({...request,headers:{accept:'application/json'}},cookies),[]);
});
test('Core aliases stay in Core and product aliases remain outside transformation',()=>{
 assert.equal(sourceImports(`import x from '@shared/ui/X'; import('@features/foo'); import 'react';`, '/core'),`import x from '/core/web/src/shared/ui/X'; import('/core/web/src/features/foo'); import 'react';`);
});

test('AI capability redirects stay on the development frontend, including 303 responses',async()=>{
 const backend=createServer((req,res)=>{
   if(req.url==='/v1/origin'){res.end(req.headers.origin);return;}
   const location=req.url==='/v1/external'?'https://example.com/docs':backendOrigin+'/core/model-service?tab=models#settings';
   res.writeHead(303,{Location:location});res.end();
 });
 await new Promise(resolve=>backend.listen(0,'127.0.0.1',resolve));
 const backendOrigin='http://127.0.0.1:'+backend.address().port;
 let frontend;
 try {
   const require=createRequire(new URL('../repos/visual-workshop/web/package.json',import.meta.url));
   const {createServer:createVite}=await import(pathToFileURL(require.resolve('vite')).href);
   frontend=await createVite({configFile:false,server:{host:'127.0.0.1',port:0,proxy:{'/v1':developmentProxy(backendOrigin,'http://127.0.0.1:19760')}}});
   await frontend.listen();
   const base='http://127.0.0.1:'+frontend.httpServer.address().port;
   const response=await fetch(base+'/v1/app/core?target=models',{redirect:'manual'});
   assert.equal(response.status,303);
   assert.equal(response.headers.get('location'),'http://127.0.0.1:19760/core/model-service?tab=models#settings');
   assert.equal((await fetch(base+'/v1/external',{redirect:'manual'})).headers.get('location'),'https://example.com/docs');
   assert.equal(await (await fetch(base+'/v1/origin',{headers:{Origin:'http://127.0.0.1:19760'}})).text(),backendOrigin);
 } finally {
   await frontend?.close();
   await new Promise(resolve=>backend.close(resolve));
 }
});
