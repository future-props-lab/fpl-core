import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,rm,readFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {createServer} from 'node:http';
import {createHash} from 'node:crypto';
import {cacheApplication,downloadUrl} from '../lib/app-distribution.js';
const sha=b=>createHash('sha256').update(b).digest('hex');
test('downloads require HTTPS or explicitly permitted isolated loopback',()=>{
 for(const url of ['file:///tmp/service.json','http://example.com/p','https://a:b@example.com/p','https://example.com/#secret']) assert.throws(()=>downloadUrl(url));
 assert.throws(()=>downloadUrl('http://127.0.0.1:1234/p'));
 assert.equal(downloadUrl('http://127.0.0.1:1234/p',true).hostname,'127.0.0.1');
});
test('publisher digest, payload digest, cancellation and cached replay',async t=>{
 const root=await mkdtemp(join(tmpdir(),'fpl-download-'));t.after(()=>rm(root,{recursive:true,force:true}));
 const payload=Buffer.from('test payload');
 const manifest={protocol:2,runtime:'go',executable:'bin/fpl-thought',web_root:'web',web_input_sha256:'a'.repeat(64),source_revisions:{'fpl-core':'1'.repeat(40),'thought-workshop':'2'.repeat(40)},engines:[],id:'dsh-thought-workshop',name:'思绪工坊',port:19363,version:'0.1',package:'@dsh-plugin-fpl/dsh-thought-workshop',platforms:['darwin-arm64'],payload:'service.zip',sha256:sha(payload),byte_size:payload.length,expanded_size:1,files:{'bin/fpl-thought':sha('a'),'web/index.html':sha('b')}};
 const bytes=Buffer.from(JSON.stringify(manifest));let bad=false;
 const server=createServer((req,res)=>res.end(req.url.endsWith('.json')?bytes:bad?'changed':payload));
 await new Promise(r=>server.listen(0,'127.0.0.1',r));t.after(()=>new Promise(r=>server.close(r)));
 const entry={id:manifest.id,name:manifest.name,manifest_url:`http://127.0.0.1:${server.address().port}/service.json`,manifest_sha256:sha(bytes)};
 await assert.rejects(cacheApplication(root,{...entry,manifest_sha256:'0'.repeat(64)},new AbortController().signal,true),e=>e.code==='manifest_digest');
 bad=true;await assert.rejects(cacheApplication(root,entry,new AbortController().signal,true),e=>e.code==='payload_digest');
 bad=false;const first=await cacheApplication(root,entry,new AbortController().signal,true);
 assert.equal(first.manifest.id,manifest.id);assert.deepEqual(await readFile(new URL('service.zip',first.url)),payload);
 bad=true;const replay=await cacheApplication(root,entry,new AbortController().signal,true);assert.equal(replay.url.href,first.url.href);
 const controller=new AbortController();controller.abort();await assert.rejects(cacheApplication(root,entry,controller.signal,true));
});
