import test from 'node:test';
import assert from 'node:assert/strict';
import {LocalService} from '../lib/lifecycle.js';
test('service control accepts only an explicit Go provider; detached HTTP connections do not start a process',async()=>{
 const base={id:'dsh-fixture',endpoint:'http://127.0.0.1:19398'};
 for(const patch of [{serviceDirectory:'/tmp/old'},{installation:new URL('file:///old')},{stateRoot:'/tmp/old'},{lockPython:'/tmp/python'}])assert.throws(()=>new LocalService({...base,...patch}),/不能混用/);
 assert.throws(()=>new LocalService({...base,id:'core'}),/标识/);
 await assert.rejects(new LocalService(base).start(),e=>e.code==='native_control_required');
 const external=new LocalService({...base,manageService:false});await external.start();await external.stop();assert.equal(await external.nativeStatus(),undefined);
});
