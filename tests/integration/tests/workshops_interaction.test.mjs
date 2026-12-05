import test from 'node:test';
import assert from 'node:assert/strict';
import {startDesktopInteractions} from '../scripts/dev-workshops-interaction.mjs';

test('desktop wake restores the existing window and only navigates to a validated app project',async()=>{
 const calls=[];let resolveAck;const ack=new Promise(resolve=>resolveAck=resolve);
 const original=globalThis.fetch;
 globalThis.fetch=async(url,options)=>{if(options.method==='POST'){calls.push(JSON.parse(options.body));resolveAck();return Response.json({ok:true});}return Response.json({id:'one',status:'queued',kind:'wake',project_id:'project-1'});};
 const window={isDestroyed:()=>false,isMinimized:()=>true,restore:()=>calls.push('restore'),show:()=>calls.push('show'),focus:()=>calls.push('focus'),webContents:{getURL:()=> 'http://127.0.0.1:19760/core/'},loadURL:async url=>calls.push(url)};
 const stop=startDesktopInteractions({getWindow:()=>window,backend:'http://127.0.0.1:19660',secret:'fixture'});
 try{await ack;assert.deepEqual(calls,['restore','show','focus','http://127.0.0.1:19760/apps/visual-workshop/projects/project-1/canvas',{id:'one',error:false}]);}finally{stop();globalThis.fetch=original;}
});
test('cancelled navigation reports failure without claiming the project opened',async()=>{
 let resolveAck;const ack=new Promise(resolve=>resolveAck=resolve);const original=globalThis.fetch;
 globalThis.fetch=async(url,options)=>{if(options.method==='POST'){resolveAck(JSON.parse(options.body));return Response.json({ok:true});}return Response.json({id:'two',status:'queued',kind:'wake',project_id:'project-2'});};
 const window={isDestroyed:()=>false,isMinimized:()=>false,show(){},focus(){},webContents:{getURL:()=> 'http://127.0.0.1:19760/apps/visual-workshop/projects/project-1/canvas'},loadURL:async()=>{throw Error('beforeunload cancelled');}};
 const stop=startDesktopInteractions({getWindow:()=>window,backend:'http://127.0.0.1:19660',secret:'fixture'});
 try{assert.deepEqual(await ack,{id:'two',error:true});}finally{stop();globalThis.fetch=original;}
});
