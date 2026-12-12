import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

declare global {
  interface Window {
    attach: {
      owner(value: string): void;
      text(): void;
      select(id: string | null): void;
      unmount(): void;
      count(n: number): void;
      preview(name: string, bytes?: number): Promise<void>;
      download(name: string): Promise<void>;
      upload(...names: string[]): Promise<void>;
      show(): Promise<void>;
      close(): void;
      dismiss(): void;
      reply(i: number, body: BodyInit, type?: string, status?: number): void;
      state(): {
        calls: [string, boolean | null][];
        errors: string[];
        added: string[];
        kept: string[];
        urls: number;
        downloads: string[];
        busy: boolean;
        files: number;
        text: string | null;
        image: boolean;
      };
    };
  }
}

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "attachments",
    `
    import React,{StrictMode} from "react";
    import {createRoot} from "react-dom/client";
    import {flushSync} from "react-dom";
    import {useConversationAttachments} from "@features/assistant/ui/useConversationAttachments";
    const root=createRoot(document.getElementById("root"));
    let hook,owner="A",mode,detail={conversation:{id:"one"}},selection=new AbortController(),references=[];
    const responses=[],calls=[],errors=[],added=[],kept=[],urls=new Set(),downloads=[];
    const create=URL.createObjectURL.bind(URL),revoke=URL.revokeObjectURL.bind(URL);
    URL.createObjectURL=blob=>{const url=create(blob);urls.add(url);return url};
    URL.revokeObjectURL=url=>{urls.delete(url);revoke(url)};
    HTMLAnchorElement.prototype.click=function(){if(this.download==="throw") throw Error("blocked");downloads.push(this.download)};
    function select(next){selection.abort();selection=new AbortController();detail=next;}
    function Host(){
      hook=useConversationAttachments({owner, previewMode:mode,
        request:(path,init={})=>new Promise(resolve=>{const i=calls.length;calls.push({path,signal:init.signal,resolve});if(responses[i])resolve(responses[i])}),
        keepModelSelection:id=>kept.push(id),setError:message=>{if(message) errors.push(message)},
        conversations:{detail,getDetail:()=>detail,references,
          captureSelection:()=>{const s=selection;return ()=>!s.signal.aborted},
          selectionSignal:()=>selection.signal,selectionPending:()=>false,
          adopt:next=>{select(next);render()},refreshList:async()=>[],
          addReference:(ref,valid)=>{if(valid())added.push(ref.name)}
        }});
      return <output>{hook.importing?"busy":"idle"}</output>;
    }
    const render=()=>flushSync(()=>root.render(<StrictMode><Host/></StrictMode>));
    const item=(name,bytes)=>({name,kind:"imports",bytes,sha256:""});
    // Ignore abort deliberately. The hook must still suppress obsolete results.
    window.attach={
      owner:value=>{owner=value;render()},text:()=>{mode="text";render()},
      select:id=>{select(id?{conversation:{id}}:null);render()},unmount:()=>root.unmount(),
      count:n=>{references=Array.from({length:n},(_,i)=>({id:String(i),source:"page"}));render()},
      preview:(name,bytes=1)=>hook.previewFile(item(name,bytes)),
      download:name=>hook.downloadFile(item(name,1)),
      upload:(...names)=>hook.importAttachments(names.map(n=>new File(["x"],n)),()=>false),
      show:()=>hook.showFiles(),close:()=>hook.setFilesOpen(false),dismiss:()=>hook.closeFilePreview(),
      reply:(i,body,type="application/json",status=200)=>{responses[i]=new Response(body,{status,headers:{"Content-Type":type}});calls[i]?.resolve(responses[i]);},
      state:()=>({calls:calls.map(c=>[c.path,c.signal?.aborted??null]),errors,added,kept,urls:urls.size,downloads,
        busy:hook.isImporting(),files:hook.workFiles.length,text:hook.filePreview?.text??null,image:!!hook.filePreview?.imageUrl})
    };
    render();
  `,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
  await expect(page.locator("output")).toHaveText("idle");
});

test("legacy text mode keeps tolerant decoding without image URLs and enforces actual bytes", async ({
  page,
}) => {
  await page.evaluate(async () => {
    const a = window.attach;
    a.text();
    const first = a.preview("图片.png");
    a.reply(0, new Uint8Array([255]), "image/png");
    await first;
  });
  await expect
    .poll(() => page.evaluate(() => window.attach.state().text))
    .toBe("�");
  const state = await page.evaluate(async () => {
    const a = window.attach;
    await a.preview("large", 1048577);
    const next = a.preview("small");
    a.reply(1, new Uint8Array(1048577), "text/plain");
    await next;
    return a.state();
  });
  expect(state.calls).toHaveLength(2);
  expect(state.errors).toEqual([
    "预览文件不能超过 1 MiB",
    "预览文件不能超过 1 MiB",
  ]);
  expect(state.urls).toBe(0);
});

test("media previews release URLs on replacement, dismissal and teardown, including batched completion", async ({
  page,
}) => {
  await page.evaluate(async () => {
    const a = window.attach;
    const first = a.preview("pic.png");
    a.reply(0, "image", "application/octet-stream");
    await first;
  });
  await expect
    .poll(() => page.evaluate(() => window.attach.state().image))
    .toBe(true);
  const result = await page.evaluate(async () => {
    const a = window.attach;
    for (const i of [1, 2]) {
      const op = a.preview("pic-" + i);
      a.reply(i, "image", "image/webp");
      await op;
    }
    a.dismiss();
    a.unmount();
    return a.state();
  });
  expect(result.urls).toBe(0);
});

test("closing file list aborts the read and prevents a hidden reload after import", async ({
  page,
}) => {
  await page.evaluate(() => {
    void window.attach.show();
  });
  const state = await page.evaluate(async () => {
    const a = window.attach;
    const upload = a.upload("note");
    a.close();
    a.reply(0, "bad json");
    a.reply(1, JSON.stringify({ name: "note", bytes: 1 }));
    a.reply(2, '{"items":[]}');
    await upload;
    return a.state();
  });
  expect(state.calls).toEqual([
    ["/v1/amadeus/conversations/one/files", true],
    ["/v1/amadeus/conversations/one/imports", null],
  ]);
  expect(state.errors).toEqual([]);
  expect(state.added).toEqual(["note"]);
});

test("download errors never create a file and all URLs are released on owner replacement", async ({
  page,
}) => {
  const state = await page.evaluate(async () => {
    const a = window.attach;
    for (const [i, name] of ["missing", "throw", "ok"].entries()) {
      const op = a.download(name);
      a.reply(i, "file", "text/plain", i === 0 ? 404 : 200);
      await op;
    }
    a.owner("B");
    return a.state();
  });
  expect(state.downloads).toEqual(["ok"]);
  expect(state.urls).toBe(0);
  expect(state.errors).toEqual(["会话文件请求失败（404）", "blocked"]);
});

for (const replacement of ["owner", "selection", "unmount"]) {
  test(
    "obsolete reads and uploads on " + replacement + " replacement",
    async ({ page }) => {
      const state = await page.evaluate(async (replacement) => {
        const a = window.attach;
        const pending = [
          a.preview("a.png"),
          a.download("b"),
          a.upload("c", "d"),
        ];
        if (replacement === "owner") {
          a.owner("B");
          a.owner("A");
        } else if (replacement === "selection") {
          a.select("two");
          a.select("one");
        } else a.unmount();
        a.reply(0, "a", "image/png");
        a.reply(1, "b");
        a.reply(2, JSON.stringify({ name: "c", bytes: 1 }));
        a.reply(3, "invalid");
        await Promise.all(pending);
        return a.state();
      }, replacement);
      expect(state.calls.map((c) => c[1])).toEqual([true, true, null]);
      expect([state.downloads, state.added, state.errors, state.urls]).toEqual([
        [],
        [],
        [],
        0,
      ]);
    },
  );
}

test("draft adoption advances selection once, imports serially and stops at current capacity", async ({
  page,
}) => {
  await page.evaluate(async () => {
    const a = window.attach;
    a.select(null);
    a.count(18);
    const pending = a.upload("note", "other", "extra");
    void a.upload("duplicate");
    a.reply(0, JSON.stringify({ id: "created" }));
    while (a.state().calls.length < 2)
      await new Promise((resolve) => setTimeout(resolve, 0));
    a.count(19);
    a.reply(1, JSON.stringify({ name: "note", bytes: 4 }));
    a.reply(2, JSON.stringify({ name: "other", bytes: 4 }));
    await pending;
  });
  const state = await page.evaluate(() => window.attach.state());
  expect(state.calls).toEqual([
    ["/v1/amadeus/conversations", null],
    ["/v1/amadeus/conversations/created/imports", null],
  ]);
  expect(state.kept).toEqual(["created"]);
  expect(state.added).toEqual(["note"]);
  expect(state.errors).toEqual([
    "other：已达到引用上限；extra：已达到引用上限",
  ]);
});

test("a streamed text preview stops reading on overflow and on dismissal", async ({
  page,
}) => {
  const result = await page.evaluate(async () => {
    const a = window.attach;
    const cancelled: number[] = [];
    for (const i of [0, 1]) {
      const operation = a.preview("note.md");
      let start!: () => void;
      const started = new Promise<void>((resolve) => {
        start = resolve;
      });
      a.reply(
        i,
        new ReadableStream({
          start(controller) {
            controller.enqueue(new Uint8Array(i === 0 ? 1048577 : 1));
          },
          pull() {
            start();
          },
          cancel() {
            cancelled.push(i);
          },
        }),
        "text/plain",
      );
      if (i === 1) {
        await started;
        a.dismiss();
      }
      await operation;
    }
    await a.preview("too-big.png", 50 * 1048576 + 1);
    const unsupported = a.preview("bad.bin");
    a.reply(2, "binary", "application/octet-stream");
    await unsupported;
    return { ...a.state(), cancelled };
  });
  expect(result.cancelled).toEqual([0, 1]);
  expect(result.calls).toHaveLength(3);
  expect(result.errors).toEqual([
    "文本预览文件不能超过 1 MiB；可以下载原文件。",
    "预览文件不能超过 50 MiB",
    "此格式暂不支持预览，请下载原文件。",
  ]);
});

test("old POST completion cannot release a replacement batch or replay a failed creation", async ({
  page,
}) => {
  const result = await page.evaluate(async () => {
    const a = window.attach;
    const old = a.upload("old");
    a.owner("B");
    const next = a.upload("fresh");
    a.reply(0, "error", "application/json", 503);
    await old;
    const pending = a.state().busy;
    void a.upload("repeat");
    a.reply(1, JSON.stringify({ name: "fresh", bytes: 1 }));
    await next;
    a.select(null);
    const draft = a.upload("unknown", "another");
    a.reply(2, "error", "application/json", 503);
    await draft;
    return { ...a.state(), pending };
  });
  expect(result.pending).toBe(true);
  expect(result.calls).toHaveLength(3);
  expect(result.added).toEqual(["fresh"]);
  expect(result.errors).toEqual(["unknown：会话文件请求失败（503）"]);
  expect(result.kept).toEqual([]);
});

test("a full draft or one filled during creation never starts a file POST", async ({
  page,
}) => {
  const state = await page.evaluate(async () => {
    const a = window.attach;
    a.select(null);
    a.count(20);
    await a.upload("full");
    a.count(19);
    const pending = a.upload("note");
    a.count(20);
    a.reply(0, JSON.stringify({ id: "created" }));
    await pending;
    return a.state();
  });
  expect(state.calls).toEqual([["/v1/amadeus/conversations", null]]);
  expect(state.errors).toEqual([
    "每轮最多引用 20 项。",
    "note：已达到引用上限",
  ]);
});
