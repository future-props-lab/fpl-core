import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,writeFile,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {applicationRequest} from '@dsh-plugin-fpl/dsh-core/dsh-runtime';
test('transport uses injected capabilities and rejects cross-origin operations',async t=>{
 const dir=await mkdtemp(join(tmpdir(),'fpl-runtime-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 const file=join(dir,'plugin.json'),endpoint=new URL('http://127.0.0.1:9999');
 await writeFile(file,JSON.stringify({endpoint:endpoint.origin,token:'synthetic-token'}),{mode:0o600});
 let calls=0;
 const ports={credentialLocation:async()=>file,fetch:async(url,options)=>{
  calls++;assert.equal(url.origin,endpoint.origin);assert.equal(options.headers.Authorization,'Bearer synthetic-token');
  return Response.json({items:[{id:'fixture'}]});
 }};
 const execute=path=>applicationRequest(ports,{credentialFile:file},endpoint,'presentation-workshop',{method:'GET',path},{},{signal:new AbortController().signal});
 assert.deepEqual(await execute('/v1/presentation-workshop/projects'),{items:[{id:'fixture'}]});
 await assert.rejects(()=>execute('https://example.invalid/'),e=>e.code==='FPL_OPERATION_ORIGIN');
 for(const id of ['.','..'])await assert.rejects(()=>applicationRequest(ports,{credentialFile:file},endpoint,'presentation-workshop',{method:'GET',path:'/v1/presentation-workshop/projects/{id}'},{path:{id}},{signal:new AbortController().signal}),e=>e.code==='FPL_INVALID_ARGS');
 assert.equal(calls,1);
});
