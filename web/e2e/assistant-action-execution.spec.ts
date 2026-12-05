import { test, expect } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "assistant-actions",
    `
import React,{useEffect,useRef,useState} from 'react';
import {createRoot} from 'react-dom/client';
import {ActionExecution} from '@features/assistant/ui/ActionExecution';
import {useAssistantActionExecution} from '@features/assistant/ui/useAssistantActionExecution';
import {decideAssistantApproval} from '@features/assistant/application/approval';
import {createAssistantApprovalTransport} from '@features/assistant/adapters/approvalHttp';
const calls=[];Reflect.set(window,'actionCalls',calls);
let wire,status='running';const encoder=new TextEncoder();
const complete=(next='completed')=>{status=next;wire.enqueue(encoder.encode(JSON.stringify({type:'end',action:{id:'action',status:next,result:{output:'实际输出'}}})));wire.close();};
Reflect.set(window,'completeAction',complete);
const transport=createAssistantApprovalTransport({
 request:async(path)=>{calls.push(path);return new Response(new ReadableStream({start(c){wire=c;c.enqueue(encoder.encode(JSON.stringify({type:'output',text:'实际输出'})+'\\n'));}}));},
 readJson:async(path)=>{calls.push(path);if(path.endsWith('/cancel')){complete('unknown');return {id:'action',status:'unknown',result:{output:'实际输出'}};}return {conversation:{id:'conversation'},actions:[{id:'action',status,result:{output:'实际输出'}}]};}
});
function Observer({owner}){
 const execution=useAssistantActionExecution(owner,transport),alive=useRef(true),currentOwner=useRef(owner);currentOwner.current=owner;
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;}},[]);
 const scope={conversationId:'conversation',actionId:'action',toolName:'run_script'};
 return <><button onClick={()=>{const captured=owner;void decideAssistantApproval({allow:true,current:{id:'action',tool_name:'run_script',arguments:{},arguments_sha256:'hash',conversationId:'conversation',runId:'run',status:'approved'},contexts:[],owner,bridge:{publishAmadeusMutation:async()=>{}},isCurrent:()=>alive.current&&currentOwner.current===captured,signal:new AbortController().signal,acceptDetail(){},execution,setError(){},transport});}}>开始脚本</button>
 {execution.state&&<ActionExecution execution={execution.state} onCancel={()=>execution.cancel(scope)}/>}</>;
}
function App(){const [owner,setOwner]=useState('A'),[open,setOpen]=useState(true);return <><h1>{owner}</h1><button onClick={()=>setOwner('B')}>切换账号</button><button onClick={()=>setOpen(false)}>关闭观察窗口</button>{open&&<Observer owner={owner}/>}</>;}
createRoot(document.getElementById('root')!).render(<App/>);
`,
  );
});
test.afterAll(async () => fixture?.close());

test("live script output and explicit action cancel preserve the real unknown receipt", async ({
  page,
}) => {
  await page.goto(fixture.url);
  await page.getByRole("button", { name: "开始脚本", exact: true }).click();
  const view = page.getByRole("region", { name: "脚本执行", exact: true });
  await expect(view.getByLabel("脚本输出", { exact: true })).toHaveText(
    "实际输出",
  );
  await view.getByRole("button", { name: "停止脚本", exact: true }).click();
  await expect(view).toContainText("结果待核实");
  await expect(view.getByLabel("脚本输出", { exact: true })).toHaveText(
    "实际输出",
  );
  await expect(
    view.getByRole("button", { name: "停止脚本", exact: true }),
  ).toHaveCount(0);
  const calls = await page.evaluate(() => Reflect.get(window, "actionCalls"));
  expect(calls.filter((path: string) => path.endsWith("/cancel"))).toEqual([
    "/v1/amadeus/conversations/conversation/actions/action/cancel",
  ]);
  expect(calls.some((path: string) => path.includes("/runs/"))).toBe(false);
});

test("late output from the old account cannot enter the replacement account", async ({
  page,
}) => {
  await page.goto(fixture.url);
  await page.getByRole("button", { name: "开始脚本", exact: true }).click();
  await expect(page.getByLabel("脚本输出", { exact: true })).toHaveText(
    "实际输出",
  );
  await page.getByRole("button", { name: "切换账号", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "B", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("region", { name: "脚本执行", exact: true }),
  ).toHaveCount(0);
  await page.evaluate(() => Reflect.get(window, "completeAction")());
  await expect(
    page.getByRole("region", { name: "脚本执行", exact: true }),
  ).toHaveCount(0);
  expect(
    await page.evaluate(() =>
      Reflect.get(window, "actionCalls").some((path: string) =>
        path.endsWith("/cancel"),
      ),
    ),
  ).toBe(false);
});

test("closing an observer does not cancel its server action", async ({
  page,
}) => {
  await page.goto(fixture.url);
  await page.getByRole("button", { name: "开始脚本", exact: true }).click();
  await expect(page.getByLabel("脚本输出", { exact: true })).toHaveText(
    "实际输出",
  );
  await page.getByRole("button", { name: "关闭观察窗口", exact: true }).click();
  await page.evaluate(() => Reflect.get(window, "completeAction")());
  expect(
    await page.evaluate(() =>
      Reflect.get(window, "actionCalls").filter((path: string) =>
        path.endsWith("/cancel"),
      ),
    ),
  ).toEqual([]);
});
