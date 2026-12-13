import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,writeFile,readFile,rm} from 'node:fs/promises';
import {readFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawn} from 'node:child_process';
import {setTimeout as delay} from 'node:timers/promises';
import {runIsolatedControl} from '../packages/js/runtime/desktop/forced-stop.mjs';

const posix={skip:process.platform==='win32'?'Private POSIX process groups are not available on Windows':false};
const originalKill=process.kill,actualKill=originalKill.bind(process);
function alive(pid){assert.ok(Number.isInteger(pid)&&pid>0,'fixture PID must be a positive integer');try{actualKill(pid,0);return true}catch(error){if(error.code==='ESRCH')return false;throw error}}
async function until(read){for(let i=0;i<200;i++){try{const value=await read();if(value)return value}catch(error){if(error.code!=='ENOENT')throw error}await delay(10)}throw Error('synthetic query did not settle')}
async function fixture(t,mode='timeout'){
 const root=await mkdtemp(join(tmpdir(),'fpl-isolated-query-'));
 const wrapperPID=join(root,'wrapper.pid'),descendantPID=join(root,'descendant.pid');
 t.after(async()=>{
  process.kill=originalKill;
  for(const file of [wrapperPID,descendantPID])try{
   const pid=Number(await readFile(file,'utf8'));
   if(alive(pid))actualKill(pid,'SIGKILL');
  }catch(error){if(!['ENOENT','ESRCH'].includes(error.code))throw error}
  await rm(root,{recursive:true,force:true});
 });
 const descendant=`require('node:fs').writeFileSync(${JSON.stringify(descendantPID)},String(process.pid));setInterval(()=>{},1000);`;
 const script=join(root,'query.mjs');
 await writeFile(script,`
  import {spawn} from 'node:child_process';import {writeFileSync,existsSync} from 'node:fs';import {setTimeout as delay} from 'node:timers/promises';
  writeFileSync(${JSON.stringify(wrapperPID)},String(process.pid));
  spawn(process.execPath,['-e',${JSON.stringify(descendant)}],{stdio:['ignore',1,2]});
  while(!existsSync(${JSON.stringify(descendantPID)}))await delay(5);
  ${mode==='timeout'?'':`setInterval(()=>process.${mode}.write('x'.repeat(1<<18)),5);`}
  setInterval(()=>{},1000);
 `);
 return {root,script,wrapperPID,descendantPID,
  run:()=>runIsolatedControl(process.execPath,[script],{cwd:root,env:{PATH:process.env.PATH},timeout:1000}),
  pids:async()=>({wrapper:Number(await readFile(wrapperPID,'utf8')),descendant:Number(await readFile(descendantPID,'utf8'))})};
}

test('normal query stdout and stderr receipts remain unchanged',async()=>{
 const result=await runIsolatedControl(process.execPath,['-e',"process.stdout.write('receipt\\n');process.stderr.write('diagnostic\\n')"]);
 assert.deepEqual(result,{stdout:'receipt\n',stderr:'diagnostic\n'});
});

for(const mode of ['timeout','stdout','stderr'])test(`${mode} reaps only the private query group and preserves an unrelated process`,posix,async t=>{
 const f=await fixture(t,mode);
 const sibling=spawn(process.execPath,['-e','setInterval(()=>{},1000)'],{stdio:'ignore'});
 t.after(()=>{if(sibling.exitCode===null&&sibling.signalCode===null)sibling.kill('SIGKILL')});
 const message=mode==='timeout'?/控制查询超时/:mode==='stdout'?/控制查询响应过大/:/控制查询错误输出过大/;
 await assert.rejects(f.run(),message);
 const pids=await f.pids();await until(()=>!alive(pids.wrapper)&&!alive(pids.descendant));
 assert.equal(alive(sibling.pid),true,'a query must not signal another process group');
});

test('missing executable has no PID to signal and preserves its spawn error',async()=>{
 await assert.rejects(runIsolatedControl('/definitely-not-installed/fpl-query',[],{timeout:100}),error=>error.code==='ENOENT');
});

test('group kill errors reject explicitly and later output does not trigger more cleanup',posix,async t=>{
 const f=await fixture(t,'stdout');let calls=0;
 process.kill=(pid,signal)=>{
  const own=Number(readFileSync(f.wrapperPID,'utf8'));
  if(pid===-own&&signal==='SIGKILL'){calls++;throw Object.assign(Error('synthetic kill denied'),{code:'EPERM'})}
  return actualKill(pid,signal);
 };
 await assert.rejects(f.run(),error=>error.code==='EPERM'&&error.message.includes('控制查询进程回收失败')&&error.cause.code==='EPERM');
 await delay(50);
 assert.equal(calls,1,'settled queries do not accumulate output or repeatedly signal');
 const pids=await f.pids();assert.equal(alive(pids.wrapper),true);assert.equal(alive(pids.descendant),true);
});

test('an already-removed private group preserves the original timeout failure',posix,async t=>{
 const f=await fixture(t);let calls=0;
 process.kill=(pid,signal)=>{
  const own=Number(readFileSync(f.wrapperPID,'utf8'));
  if(pid===-own&&signal==='SIGKILL'){
   calls++;actualKill(pid,signal);throw Object.assign(Error('already removed'),{code:'ESRCH'});
  }
  return actualKill(pid,signal);
 };
 await assert.rejects(f.run(),error=>error.message==='强制停止的控制查询超时');
 const pids=await f.pids();await until(()=>!alive(pids.wrapper)&&!alive(pids.descendant));
 assert.equal(calls,1);
});
