import test from 'node:test';import assert from 'node:assert/strict';import{mkdtemp,writeFile,unlink,readFile,rm}from'node:fs/promises';import{tmpdir}from'node:os';import{join}from'node:path';import{createServer}from'node:http';import{claimDesktopState}from'../packages/js/runtime/desktop/lifecycle.mjs';
test('public handoff survives a slow stop response without unlinking a live owner',async()=>{
 const root=await mkdtemp(join(tmpdir(),'fpl-public-handoff-')),path=join(root,'.desktop-runtime.json');let requests=0;
 const server=createServer((req,res)=>{assert.equal(req.headers['x-fpl-runtime'],'original-owner');requests++;setTimeout(()=>res.end(JSON.stringify({state:'stopping'})),100)});await new Promise(r=>server.listen(0,'127.0.0.1',r));
 await writeFile(path,JSON.stringify({version:1,pid:process.pid,port:server.address().port,token:'original-owner',mode:'hot-dev'}),{mode:0o600});
 let preserved=false;const release=setTimeout(async()=>{preserved=JSON.parse(await readFile(path,'utf8')).token==='original-owner';await unlink(path)},150);
 try{const lease=await claimDesktopState(root,{mode:'desktop',onSwitch:async()=>({state:'busy'}),timeout:1000,controlTimeout:20,retryDelay:10});assert.equal(preserved,true);assert.ok(requests>0);assert.notEqual(JSON.parse(await readFile(path,'utf8')).token,'original-owner');await lease.release()}
 finally{clearTimeout(release);server.closeAllConnections();await new Promise(r=>server.close(r));await rm(root,{recursive:true,force:true})}
});
