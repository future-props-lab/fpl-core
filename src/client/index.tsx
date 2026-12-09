import React,{useEffect,useState} from 'react';
import type {Context} from '@deepseek-ai/cordis';
import {remoteInfo} from '../remote.js';
type RemoteResult<T>={ok:true;value:T}|{ok:false;error:{message:string}};
import type {CoreResult} from '../contracts.js';
function Panel({api}:{api:(method:'state')=>Promise<any>}){
 const [state,setState]=useState<any>(),[error,setError]=useState('');
 useEffect(()=>{let active=true;const refresh=()=>api('state').then(v=>{if(active){setState(v);setError('')}}).catch(e=>{if(active)setError(e.message)});void refresh();const timer=setInterval(refresh,5000);return()=>{active=false;clearInterval(timer)}},[api]);
 return <section style={{padding:24,maxWidth:680}}><h2>FPL 工坊连接</h2><p>账号、模型、任务和素材由各工坊管理。请打开对应工坊进行设置。</p>{error&&<p role="alert">{error}</p>}<ul>{(state?.applications||[]).map((a:any)=><li key={a.id}>{a.dashboard?.url?<a href={a.dashboard.url} target="_blank" rel="noreferrer">{a.name}</a>:a.name}</li>)}</ul></section>;
}
export const inject=['remote','slots'];
export async function apply(ctx:Context){const services=ctx as any,unmount=await services.remote.$mount(remoteInfo);const fiber=ctx.inject(['remote.dshCore'],(scope:Context)=>{
 const api=async(method:'state')=>{const transport=await remoteInfo.methods['dshCore/invoke'].invoke((scope as any).remote,{request:{method,params:{}}}) as RemoteResult<unknown>;if(!transport.ok)throw Error(transport.error.message);const result=transport.value as CoreResult<any>;if(!result.ok)throw Error(result.error.message);return result.value};
 scope.effect(()=>services.slots.inject('settings.section',()=>services.slots.register({name:'settings.section',id:'dsh-core',order:45,label:()=> 'FPL 工坊连接',inject:()=>({api})},Panel)));
 });try{await fiber}catch(error){await fiber.dispose();await unmount();throw error}return async()=>{await fiber.dispose();await unmount()};}
