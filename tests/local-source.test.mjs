import { test } from 'node:test';
import assert from 'node:assert/strict';
import { copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { spawnSync } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';

const service = 'dsh-audio-annotation';
const ready = {
  schema_version: 1, runtime: 'go', service, instance: 'owned',
  running: true, ready: true, boot_id: 'first', origin: 'http://127.0.0.1:34219',
};

async function fixture(t) {
  const dir = await mkdtemp(join(tmpdir(), 'local-source-'));
  t.after(() => rm(dir, {recursive:true, force:true}));
  const file = name => join(dir, name);
  // Substitute only the desktop executable resolver. No Electron, network or existing service.
  await copyFile(new URL('../packages/js/runtime/desktop/local-source.mjs', import.meta.url), file('local-source.mjs'));
  await writeFile(file('development-app.mjs'), "export const developmentDesktopExecutable = () => process.env.FAKE_DESKTOP;");
  await writeFile(file('entry.mjs'), `import {runLocalSource} from './local-source.mjs';
    await runLocalSource({root:process.cwd(), applicationId:'${service}',title:'Test'});`);
  await writeFile(file('go-owner.json'), JSON.stringify({application_id:service,runtime:'go',embedded_core:true,instance:'owned'}));
  await mkdir(file('desktop'));
  await writeFile(file('opened'),'');
  await writeFile(file('desktop/main.mjs'), `import {appendFileSync} from 'node:fs';
    appendFileSync('opened',process.env.FPL_APPLICATION_LOCAL_URL+'\\n');`);
  await writeFile(file('cli'), `#!/usr/bin/env node
    const fs = require('node:fs'), action = process.argv[2];
    fs.appendFileSync('calls', action + '\\n');
    if (action === 'status' && process.env.CHANGE) fs.appendFileSync('config', ' ');
    console.log(action === 'start' ? process.env.START : process.env.STATE);
  `, {mode:0o700});
  const run = async (action, first = ready, second = first, env = {}) => {
    const config = {mode:'embedded',version:2,application:service,application_binary:file('cli'),
      application_root:dir,application_port:34219,web_root:dir,environment:{}};
    await writeFile(file('config'), JSON.stringify(config), {mode:0o600});
    await writeFile(file('calls'), '');
    const result = spawnSync(process.execPath, ['entry.mjs',action,'--runtime',file('config')], {
      cwd:dir,encoding:'utf8',timeout:10000,
      env:{PATH:process.env.PATH,FAKE_DESKTOP:process.execPath,START:JSON.stringify(first),STATE:JSON.stringify(second),...env},
    });
    assert.ifError(result.error);
    return {...result,calls:(await readFile(file('calls'),'utf8')).trim().split('\n')};
  };
  return {run,opened:() => readFile(file('opened'),'utf8'),missing:file('missing')};
}

test('an existing instance on another port never authorizes a desktop URL; status and stop remain usable', async t => {
  const {run} = await fixture(t);
  const old = {...ready, origin:'http://127.0.0.1:34218'};
  for (const action of ['open','start']) {
    const result = await run(action,old);
    assert.notEqual(result.status,0);
    assert.match(result.stderr,/端口/);
    assert.equal(result.stdout,'');
    assert.deepEqual(result.calls,['start']);
  }
  for (const action of ['status','stop','resume']) {
    const result = await run(action,old);
    assert.equal(result.status,0,result.stderr);
    assert.equal(JSON.parse(result.stdout).application.origin,old.origin);
    assert.deepEqual(result.calls,[action]);
  }
});

test('start checks the receipt and revalidates the running instance and configuration', async t => {
  const {run} = await fixture(t);
  for (const mismatch of [{ready:'true'},{running:false},{runtime:'other'},{service:'other'},
    {instance:'other'},{boot_id:''},{origin:ready.origin+'/path'}]) {
    const result = await run('start',{...ready,...mismatch});
    assert.notEqual(result.status,0,JSON.stringify(mismatch));
    assert.equal(result.stdout,'');
    assert.deepEqual(result.calls,['start']);
  }
  for (const change of [{ready:false},{boot_id:'second'},{origin:'http://127.0.0.1:34220'},null]) {
    const result = await run('start',ready,{...ready,...change},change ? {} : {CHANGE:'1'});
    assert.notEqual(result.status,0,JSON.stringify(change));
    assert.equal(result.stdout,'');
    assert.deepEqual(result.calls,['start','status']);
  }
  const success = await run('start');
  assert.equal(success.status,0,success.stderr);
  assert.deepEqual(JSON.parse(success.stdout),{ready:true,url:ready.origin+'/__desktop/entry'});
  assert.deepEqual(success.calls,['start','status']);
});

test('open reports success only after spawning once with the verified address', async t => {
  const {run,opened,missing} = await fixture(t);
  const failure = await run('open',ready,ready,{FAKE_DESKTOP:missing});
  assert.notEqual(failure.status,0);
  assert.equal(failure.stdout,'');
  const replaced = await run('open',ready,{...ready,boot_id:'second'});
  assert.notEqual(replaced.status,0);
  assert.equal(replaced.stdout,'');
  assert.equal(await opened(),'');
  const success = await run('open');
  assert.equal(success.status,0,success.stderr);
  assert.deepEqual(success.calls,['start','status']);
  const url = ready.origin+'/__desktop/entry';
  assert.deepEqual(JSON.parse(success.stdout),{ready:true,url});
  for(let i=0;i<100&&!await opened();i++) await delay(20);
  assert.equal(await opened(),url+'\n');
});
