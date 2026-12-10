import test from 'node:test';
import assert from 'node:assert/strict';
import {conversationUsage,conversationTimeline,buildAgentHistory} from '../packages/js/core-ui/dist/assistant-model.js';
const run=(id,conversation='a',total=10)=>({id,conversation_id:conversation,model_id:'fixture',status:'completed',partial_text:'',usage:{total_tokens:total}});
test('usage deduplicates recovered snapshots and excludes another conversation',()=>{
 const older={run:run('one','a',10),events:[{sequence:1}]};
 const newer={run:run('one','a',20),events:[{sequence:2}]};
 const result=conversationUsage('a',[older,newer,{run:run('other','b',999),events:[]}],run('one','a',30));
 assert.equal(result.runCount,1);
 assert.equal(result.rows.find(row=>row.key==='total_tokens').total,20);
 assert.equal(result.current.usage.total_tokens,20);
});
test('recovered assistant events replace persisted duplicate messages without losing user input',()=>{
 const messages=[{id:'u',role:'user',content:'question',references:[],created_at:'2026-01-01'},
 {id:'answer',role:'assistant',content:'answer',references:[],created_at:'2026-01-02',run_id:'r'}];
 const runs=[{run:run('r'),events:[{sequence:1,kind:'assistant_message',payload:{text:'answer'},created_at:'2026-01-02'}]}];
 const timeline=conversationTimeline(messages,runs,[],[]);
 assert.equal(timeline.filter(item=>item.kind==='message'&&item.message.content==='answer').length,1);
 const transcript=buildAgentHistory(messages,runs,[],[]);
 assert.equal(transcript.filter(item=>item.role==='user').length,1);
 assert.equal(transcript.filter(item=>item.role==='assistant'&&item.content==='answer').length,1);
});
