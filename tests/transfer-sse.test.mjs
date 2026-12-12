import assert from "node:assert/strict";
import test from "node:test";
import { createSseClient, readSse } from "../packages/js/sdk/transfer/sse.ts";

const encode = (text) => new TextEncoder().encode(text);

test("SSE decodes split UTF-8, mixed delimiters, comments, multiline JSON and a trailing frame", async () => {
  const bytes = encode(
    ': ping\r\nevent: chunk\r\ndata: {"title":\r\ndata: "跨行"}\r\n\r\ndata: 2\r\rdata: [3]\n\ndata: "末帧"',
  );
  const stream = new ReadableStream({
    start(controller) {
      for (const byte of bytes) controller.enqueue(Uint8Array.of(byte));
      controller.close();
    },
  });
  const events = [];
  await readSse(stream, {
    signal: new AbortController().signal,
    onEvent: (event) => events.push(event),
  });
  assert.deepEqual(events, [{ title: "跨行" }, 2, [3], "末帧"]);
  assert.equal(stream.locked, false);
});

test("abort interrupts a pending read and releases its lock even if the producer rejects cleanup", async () => {
  const controller = new AbortController();
  const reason = new Error("closed");
  let cancelled;
  const stream = new ReadableStream({
    cancel(value) {
      cancelled = value;
      throw Error("cleanup failed");
    },
  });
  const result = readSse(stream, {
    signal: controller.signal,
    onEvent: () => assert.fail(),
  });
  controller.abort(reason);
  await assert.rejects(result, (error) => error === reason);
  assert.equal(cancelled, reason);
  assert.equal(stream.locked, false);
});

test("abort from a handler skips any remaining events already buffered", async () => {
  const controller = new AbortController();
  const stream = new ReadableStream({
    start(c) {
      c.enqueue(encode("data: 1\n\ndata: 2\n\n"));
    },
  });
  const seen = [];
  await assert.rejects(
    readSse(stream, {
      signal: controller.signal,
      onEvent(value) {
        seen.push(value);
        controller.abort();
      },
    }),
    { name: "AbortError" },
  );
  assert.deepEqual(seen, [1]);
  assert.equal(stream.locked, false);
});

test("a rejected handler cancels the producer without replacing its error", async () => {
  const failure = new SyntaxError("application error");
  let reason;
  const stream = new ReadableStream({
    start(c) {
      c.enqueue(encode("data: {}\n\n"));
    },
    cancel(error) {
      reason = error;
    },
  });
  await assert.rejects(
    readSse(stream, {
      signal: new AbortController().signal,
      onEvent: async () => {
        throw failure;
      },
    }),
    (error) => error === failure,
  );
  assert.equal(reason, failure);
  assert.equal(stream.locked, false);
});

test("a failed stream preserves its transport error and releases its lock", async () => {
  const failure = new Error("disconnected");
  const stream = new ReadableStream({
    start(c) {
      c.error(failure);
    },
  });
  await assert.rejects(
    readSse(stream, {
      signal: new AbortController().signal,
      onEvent: () => assert.fail(),
    }),
    (error) => error === failure,
  );
  assert.equal(stream.locked, false);
});

test("an aborted request is not submitted; refusal or an empty body is never retried", async () => {
  let sends = 0;
  const post = createSseClient({
    send: async () =>
      ++sends === 1
        ? Response.json({ detail: { message: "denied" } }, { status: 403 })
        : new Response(null, { status: 204 }),
    error: (message, problem, status) =>
      Object.assign(new Error(message), { problem, status }),
  });
  const submit = (signal) =>
    post({
      path: "/v1/events",
      body: {},
      signal,
      onEvent: () => assert.fail(),
      defaultErrorMessage: "failed",
    });
  await assert.rejects(submit(AbortSignal.abort()), { name: "AbortError" });
  assert.equal(sends, 0);
  await assert.rejects(submit(new AbortController().signal), {
    message: "denied",
    status: 403,
  });
  assert.equal(sends, 1);
  await assert.rejects(
    submit(new AbortController().signal),
    (error) => error.problem.code === "stream_unavailable",
  );
  assert.equal(sends, 2);
});
