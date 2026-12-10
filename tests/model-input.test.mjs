import test from 'node:test';
import assert from 'node:assert/strict';
import {generationFields,parameterDefaults,projectParameters,parameterError,referencePolicy,modelParameterKey} from '../packages/js/core-ui/model-input.ts';

test('model declarations isolate controls and requests across U06 → U17 → U06',()=>{
 const a={id:'u06',kind:'video',workflow_capabilities:{parameters:{width:{default:1344,minimum:256,maximum:2048,step:32},height:{default:768,minimum:256,maximum:2048,step:32},seed:{default:null,minimum:0,maximum:2**50,step:1}},supports_ratio:false,reference_limits:{image:9,audio:3,video:0}}};
 const b={id:'u17',kind:'video',workflow_capabilities:{parameters:{megapixels:{default:.9,minimum:.1,maximum:2,step:.1},upscale_factor:{default:1.5,minimum:1,maximum:2,step:.1}},supports_ratio:true,reference_limits:{image:9,audio:3,video:1}}};
 const memory=new Map(),key=m=>modelParameterKey('connection',m.id,'video');
 memory.set(key(a),projectParameters(generationFields(a),{width:1024,height:768,duration:6,seed:42}));
 const firstB=projectParameters(generationFields(b),{});
 assert.equal(firstB.megapixels,undefined);assert.equal(firstB.width,undefined);assert.equal(firstB.seed,undefined);
 assert.deepEqual(projectParameters(generationFields(a),memory.get(key(a))),{width:1024,height:768,duration:6,seed:42});
 assert.notEqual(modelParameterKey('other','u06','video'),key(a));
 assert.match(parameterError(generationFields(a),{...memory.get(key(a)),width:1030}),/32/);
 assert.match(parameterError(generationFields(b),{...firstB,width:1344}),/未确认参数 width/);
});
test('optional workflow defaults describe omission and never imply required input',()=>{
 const fields=generationFields({id:'u06',kind:'video',workflow_capabilities:{parameters:{width:{default:1344,minimum:256,maximum:2048,step:32}},supports_ratio:false,reference_limits:{}}});
 assert.equal(fields.width.default,1344);assert.equal(fields.width.required,false);
 assert.deepEqual(projectParameters(fields,{}),{});
 assert.match(parameterError(fields,{}),/duration/);
 assert.equal(parameterError(fields,{duration:5,width:''}),'');
 assert.equal(fields.duration.required,true);
 assert.match(parameterError(fields,{duration:5,width:1030}),/32/);
 assert.equal(parameterError({mode:{label:'模式',type:'string',required:true,default:'quality'}},{mode:''}),'');
 const h3={duration:{label:'时长',type:'number',default:5,required:false,minimum:1,maximum:15,step:1}};
 assert.deepEqual(projectParameters(h3,{}),{});assert.equal(parameterError(h3,{}),'');
 assert.match(parameterError(h3,{duration:1.5}),/整数/);
});
test('unknown models never fabricate resolution, ratio or reference capacity',()=>{
 assert.deepEqual(generationFields({id:'unknown',kind:'video'}),{});
 assert.deepEqual(parameterDefaults({}),{});
 const kept=[{id:'video',mime_type:'video/mp4'}];
 const result=referencePolicy(kept,{},[]);assert.deepEqual(result.active,[]);assert.match(result.reasons.video,/未声明/);assert.equal(kept.length,1);
});
test('unsupported types auto-disable while count overflow requires explicit participation',()=>{
 const files=[{id:'a',mime_type:'image/png'},{id:'b',mime_type:'image/png'},{id:'sound',mime_type:'audio/wav'},{id:'video',mime_type:'video/mp4'}];
 let p=referencePolicy(files,{image:1,audio:3,video:0},[]);
 assert.deepEqual(p.active.map(f=>f.id),['a','b','sound']);assert.match(p.error,/参与 2 个，上限 1/);assert.match(p.reasons.video,/本次不使用/);
 p=referencePolicy(files,{image:1,audio:3,video:0},['b']);assert.equal(p.error,'');assert.deepEqual(p.active.map(f=>f.id),['a','sound']);
 p=referencePolicy(files,{image:9,audio:3,video:1},['b']);assert.equal(p.reasons.video,undefined);assert.match(p.reasons.b,/手动取消/);assert.equal(files.length,4);
});
test('format/size failures retain the explicit subset and identify the material',()=>{
 const files=[{id:'a',name:'不兼容.wav',mime_type:'audio/wav',byte_size:60*1024*1024}];
 const p=referencePolicy(files,{audio:3},[],{audio:['audio/mpeg']},45*1024*1024);
 assert.equal(p.active.length,1);assert.match(p.error,/不兼容.wav.*audio\/wav/);
 assert.equal(referencePolicy(files,{audio:3},['a']).error,'');
});
test('interface updates revalidate retained settings; blank optional seed is absent',()=>{
 const fields={seconds:{label:'时长',type:'number',minimum:4,maximum:15,step:1,required:true},seed:{label:'种子',type:'number',minimum:0,step:1}};
 assert.match(parameterError(fields,{seconds:2}),/seconds.*4–15/);
 assert.equal(parameterError(fields,{seconds:6,seed:null}),'');
 assert.match(parameterError(fields,{seconds:6,seed:2**54}),/精确/);
});
