import test from 'node:test';
import assert from 'node:assert/strict';
import {readStudioDraft,writeStudioDraft,studioDraftKey} from '../web/src/features/models/conversation/modelStudioDraft.ts';
const draft=()=>({version:1,prompt:'生成图像',parameters:'{"size":"1024x1024"}',modelId:'model',capability:'image_generation',media:[{id:'reference',name:'参考.png',mime_type:'image/png'}],pending:{request_id:'unknown-submit',body:{prompt:'生成图像'}},pendingInput:{task:'original-agent',request_id:'unknown-input',text:'补充',parts:[]},taskId:'original-agent'});
test('drafts preserve uncertain receipts and inputs across a reload, isolated by application and account',()=>{
 const values=new Map();const storage={getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v)};
 const key=studioDraftKey('visual','owner');writeStudioDraft(storage,key,draft());
 assert.deepEqual(readStudioDraft(storage,key),draft());
 assert.equal(readStudioDraft(storage,studioDraftKey('video','owner')),null);
 assert.equal(readStudioDraft(storage,studioDraftKey('visual','other')),null);
});
test('invalid drafts remain intact for review; unavailable storage propagates instead of claiming a save',()=>{
 const raw='{"version":2,"pending":{"request_id":"do-not-replay"}}';
 assert.throws(()=>readStudioDraft({getItem:()=>raw},'draft'),/原记录已保留/);
 assert.throws(()=>writeStudioDraft({setItem(){throw Error('quota');}},'draft',draft()),/quota/);
});
test('per-model parameter history and manual material choices survive reload without changing pending requests',()=>{
 const values=new Map();const storage={getItem:k=>values.get(k),setItem:(k,v)=>values.set(k,v)};
 const value={...draft(),parameterMemory:{'["p","a","video"]':'{"duration":6}','["p","b","video"]':'{"duration":12}'},omittedMedia:['reference']};
 writeStudioDraft(storage,'draft',value);assert.deepEqual(readStudioDraft(storage,'draft'),value);
 assert.throws(()=>readStudioDraft({getItem:()=>JSON.stringify({...value,parameterMemory:{a:42}})},'draft'),/原记录已保留/);
});
