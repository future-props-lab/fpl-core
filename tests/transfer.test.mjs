import test from "node:test";
import assert from "node:assert/strict";
import {
  createTransferClient,
  measureResponse,
} from "../packages/js/sdk/transfer/index.ts";

function fixture(t) {
  const sent = [];
  const progress = [];
  let released = 0;
  const original = globalThis.XMLHttpRequest;
  t.after(() => {
    if (original) globalThis.XMLHttpRequest = original;
    else delete globalThis.XMLHttpRequest;
  });
  globalThis.XMLHttpRequest = class {
    upload = {};
    headers = new Headers();
    open(method, url) {
      this.method = method;
      this.url = url;
    }
    setRequestHeader(key, value) {
      this.headers.set(key, value);
    }
    send(body) {
      this.body = body;
      sent.push(this);
    }
    abort() {
      this.aborted = true;
      this.onabort?.();
    }
    getAllResponseHeaders() {
      return "X-Revision: v1:2\r\n";
    }
  };
  const client = createTransferClient(async (request, dispatch) => {
    request.headers.set("X-FPL-Editor-Session", "active");
    try {
      return await dispatch(request);
    } finally {
      released++;
    }
  });
  const controller = new AbortController();
  function start(onProgress = (value) => progress.push(value)) {
    const body = new FormData();
    const request = new Request("https://test.invalid/v1/files", {
      method: "POST",
      body,
    });
    return client.request(request, {
      body,
      signal: controller.signal,
      onProgress,
    });
  }
  return {
    sent,
    progress,
    client,
    controller,
    start,
    get released() {
      return released;
    },
  };
}

test("each serializer keeps its own form, credentials and host headers; XHR sets its multipart boundary", async (t) => {
  const f = fixture(t);
  const one = f.client.createUploadTransfer((value) =>
    f.progress.push(value.phase),
  );
  const two = f.client.createUploadTransfer(() => {});
  const form = one.capture(new FormData());
  two.capture(new FormData());
  const request = new Request("https://test.invalid/v1/files", {
    method: "POST",
    credentials: "include",
    body: form,
    headers: { "X-CSRF-Token": "host" },
  });
  const pending = one.fetch(request);
  const [xhr] = f.sent;
  assert.equal(xhr.body, form);
  assert.equal(xhr.withCredentials, true);
  assert.equal(xhr.headers.has("Content-Type"), false);
  assert.equal(xhr.headers.get("X-CSRF-Token"), "host");
  assert.equal(xhr.headers.get("X-FPL-Editor-Session"), "active");
  xhr.upload.onprogress({ loaded: 9, total: 9, lengthComputable: true });
  xhr.upload.onload();
  xhr.status = 204;
  xhr.onload();
  const response = await pending;
  assert.equal(response.status, 204);
  assert.equal(response.headers.get("X-Revision"), "v1:2");
  assert.deepEqual(f.progress, [
    "transferring",
    "transferring",
    "processing",
    "completed",
  ]);
  assert.equal(f.released, 1);
});

test("abort before dispatch or from initial progress does not send a write", async (t) => {
  const f = fixture(t);
  await assert.rejects(
    f.start(() => f.controller.abort()),
    { name: "AbortError" },
  );
  await assert.rejects(f.start(), { name: "AbortError" });
  assert.equal(f.sent.length, 0);
  assert.equal(f.released, 2);
});

for (const kind of ["abort", "error", "timeout"]) {
  test(`upload ${kind} releases once, never completes and never retries`, async (t) => {
    const f = fixture(t);
    const pending = f.start();
    const [xhr] = f.sent;
    if (kind === "abort") f.controller.abort();
    else xhr["on" + kind]();
    await assert.rejects(pending, {
      name: kind === "abort" ? "AbortError" : "TypeError",
    });
    f.controller.abort();
    assert.equal(xhr.aborted === true, kind === "abort");
    assert.equal(xhr.onload, null);
    assert.equal(f.sent.length, 1);
    assert.equal(f.released, 1);
    assert.equal(
      f.progress.some((p) => p.phase === "completed"),
      false,
    );
  });
}

test("cancelling a pending stream propagates the reason and does not report completion", async () => {
  const progress = [];
  let reason;
  const original = new Response(
    new ReadableStream({
      cancel(value) {
        reason = value;
      },
    }),
  );
  const measured = measureResponse(original, (p) => progress.push(p));
  const reader = measured.body.getReader();
  const pending = reader.read();
  await Promise.resolve();
  await reader.cancel("left page");
  assert.equal((await pending).done, true);
  assert.equal(original.body.locked, false);
  assert.equal(reason, "left page");
  assert.equal(
    progress.some((p) => p.phase === "completed"),
    false,
  );
});

test("measure decoded bytes; bypass SSE and failed responses", async () => {
  const events = [];
  const record = (p) => events.push(p);
  for (const response of [
    new Response("data: x", {
      headers: { "content-type": "text/event-stream" },
    }),
    new Response("oops", { status: 409 }),
  ]) {
    assert.equal(measureResponse(response, record), response);
  }
  assert.deepEqual(events, []);
  const compressed = new Response("hello", {
    headers: { "content-encoding": "gzip", "content-length": "10" },
  });
  assert.equal(await measureResponse(compressed, record).text(), "hello");
  assert.equal(events.at(-1).phase, "completed");
  assert.equal(events.at(-1).loaded, 5);
  assert.equal(
    events.every((e) => e.total === undefined),
    true,
  );
});

test("failure while handling the terminal XHR event still releases the request", async (t) => {
  const f = fixture(t);
  const pending = f.start((p) => {
    if (p.phase === "completed") throw new Error("progress failed");
  });
  const [xhr] = f.sent;
  xhr.status = 204;
  xhr.onload();
  await assert.rejects(pending, /progress failed/);
  assert.equal(f.released, 1);
  assert.equal(f.sent.length, 1);
});
