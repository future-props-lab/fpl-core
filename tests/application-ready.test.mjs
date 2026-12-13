import test from "node:test";
import assert from "node:assert/strict";
import { watchApplicationReady } from "../packages/js/runtime/dsh/application-ready.mjs";

const flush = async () => { for (let i = 0; i < 12; i++) await Promise.resolve(); };
const ready = (application = "host") => ({ ok: true, json: async () => ({ status: "ready", application }) });
function fixture(t, fetch) {
  const requests = [], timers = [], states = [], events = [];
  let active = 0;
  t.mock.method(globalThis, "fetch", (url, options) => new Promise((resolve, reject) => {
    requests.push({ url, options, resolve, reject });
    fetch?.(requests.at(-1));
  }));
  t.mock.method(globalThis, "setInterval", (run, delay) => { const timer = { run, delay }; timers.push(timer); return timer; });
  t.mock.method(globalThis, "clearInterval", timer => { timer.cleared = true; });
  const dispose = watchApplicationReady({ endpoint: new URL("http://127.0.0.1:1234"), application: "host", register(state) {
    assert.equal(active++, 0, "replace the previous registration first");
    states.push(state); events.push("register:" + state);
    return () => { active--; events.push("remove:" + state); };
  }});
  t.after(dispose);
  return { requests, timers, states, events, dispose, active: () => active };
}

test("registers offline immediately and probes the host endpoint with timeout and no redirects", async t => {
  const f = fixture(t);
  assert.deepEqual(f.states, [false]);
  assert.equal(f.requests[0].url.href, "http://127.0.0.1:1234/ready");
  assert.equal(f.requests[0].options.redirect, "error");
  assert.ok(f.requests[0].options.signal instanceof AbortSignal);
  assert.equal(f.timers[0].delay, 5000);
  f.requests[0].resolve(ready()); await flush();
  assert.deepEqual(f.states, [false, true]);
  assert.deepEqual(f.events, ["register:false", "remove:false", "register:true"]);
});

test("same ready state does not repeat registration, changes replace exactly once", async t => {
  const f = fixture(t);
  for (const response of [ready(), ready(), { ok: false }, { ok: false }, ready()]) {
    f.requests.at(-1).resolve(response); await flush(); f.timers[0].run();
  }
  assert.deepEqual(f.states, [false, true, false, true]);
  assert.equal(f.active(), 1);
});

test("wrong application and a non-ready status remain offline", async t => {
  const f = fixture(t);
  for (const response of [ready("different"), { ok: true, json: async () => ({status: "starting", application: "host"}) }, { ok: true, json: async () => null }]) {
    f.requests.at(-1).resolve(response); await flush(); f.timers[0].run();
  }
  assert.deepEqual(f.states, [false]);
});

test("network and malformed JSON failures publish offline and later recover", async t => {
  const f = fixture(t);
  f.requests[0].resolve(ready()); await flush(); f.timers[0].run();
  f.requests[1].reject(new Error("network unavailable")); await flush(); f.timers[0].run();
  f.requests[2].resolve({ok: true, json: async () => { throw new SyntaxError("invalid JSON"); }}); await flush(); f.timers[0].run();
  f.requests[3].resolve(ready()); await flush();
  assert.deepEqual(f.states, [false, true, false, true]);
});

test("interval ticks coalesce while fetch or its response body is pending", async t => {
  const f = fixture(t);
  f.timers[0].run(); f.timers[0].run(); assert.equal(f.requests.length, 1);
  let finishBody;
  f.requests[0].resolve({ok: true, json: () => new Promise(resolve => {finishBody = resolve;})}); await flush();
  f.timers[0].run(); assert.equal(f.requests.length, 1);
  finishBody({status: "ready", application: "host"}); await flush();
  f.timers[0].run(); assert.equal(f.requests.length, 2);
});

test("dispose aborts owned fetch, clears polling and removes registration once", async t => {
  const f = fixture(t);
  f.dispose(); f.dispose(); f.timers[0].run();
  assert.equal(f.requests[0].options.signal.aborted, true);
  assert.equal(f.timers[0].cleared, true);
  assert.equal(f.requests.length, 1);
  assert.equal(f.active(), 0);
  assert.deepEqual(f.events, ["register:false", "remove:false"]);
  f.requests[0].resolve(ready()); await flush();
  assert.deepEqual(f.states, [false]);
});

test("late response body or rejection after dispose cannot register again", async t => {
  const f = fixture(t);
  let finishBody;
  f.requests[0].resolve({ok: true, json: () => new Promise(resolve => {finishBody = resolve;})}); await flush();
  f.dispose(); finishBody({status: "ready", application: "host"}); await flush();
  assert.deepEqual(f.states, [false]); assert.equal(f.active(), 0);
  // A separate observer with a pending transport rejects after it has detached.
  const other = fixture(t);
  other.dispose(); other.requests[0].reject(new Error("late abort")); await flush();
  assert.deepEqual(other.states, [false]); assert.equal(other.active(), 0);
});

test("independent observers do not share readiness or cancellation", async t => {
  const f = fixture(t);
  let registered = 0;
  const dispose = watchApplicationReady({endpoint:"http://127.0.0.1:4321", application:"other", register() {registered++; return () => {registered--;};}});
  t.after(dispose);
  assert.equal(f.requests.length, 2);
  f.dispose();
  assert.equal(f.requests[0].options.signal.aborted, true);
  assert.equal(f.requests[1].options.signal.aborted, false);
  f.requests[1].resolve(ready("other")); await flush();
  assert.equal(registered, 1); assert.equal(f.active(), 0);
});

test("failed initial registration throws before starting a probe or timer", t => {
  t.mock.method(globalThis, "fetch", () => {throw new Error("must not probe");});
  t.mock.method(globalThis, "setInterval", () => {throw new Error("must not poll");});
  assert.throws(() => watchApplicationReady({endpoint:"http://127.0.0.1:9", application:"host", register() {throw new Error("host unavailable");}}), /host unavailable/);
  assert.equal(globalThis.fetch.mock.callCount(), 0);
  assert.equal(globalThis.setInterval.mock.callCount(), 0);
});

test("failed poll registration clears deduplication state and recovers on a later poll", async t => {
  const requests = [], states = [];
  let poll, fail = false, active = 0;
  t.mock.method(globalThis, "fetch", () => new Promise(resolve => requests.push(resolve)));
  t.mock.method(globalThis, "setInterval", fn => {poll = fn; return 1;});
  t.mock.method(globalThis, "clearInterval", () => {});
  const dispose = watchApplicationReady({endpoint:"http://127.0.0.1:9", application:"host", register(state) {
    if (fail) throw new Error("registration temporarily unavailable");
    assert.equal(active++, 0); states.push(state); return () => {active--;};
  }});
  t.after(dispose);
  fail = true; requests[0](ready()); await flush();
  assert.equal(active, 0); assert.deepEqual(states, [false]);
  fail = false; poll(); requests[1](ready()); await flush();
  assert.equal(active, 1); assert.deepEqual(states, [false, true]);
});

test("synchronous host detachment during replacement cannot leave a registration behind", async t => {
  const requests = [];
  let dispose, active = 0, calls = 0;
  t.mock.method(globalThis, "fetch", () => new Promise(resolve => requests.push(resolve)));
  t.mock.method(globalThis, "setInterval", () => 1);
  t.mock.method(globalThis, "clearInterval", () => {});
  dispose = watchApplicationReady({endpoint:"http://127.0.0.1:9", application:"host", register(state) {
    active++; calls++;
    if (state) dispose();
    return () => {active--;};
  }});
  t.after(dispose);
  requests[0](ready()); await flush();
  assert.equal(calls, 2); assert.equal(active, 0);
  dispose(); assert.equal(active, 0);
});

test("detachment from the old registration's remover stops the replacement", async t => {
  const requests = [];
  let dispose, active = 0, calls = 0;
  t.mock.method(globalThis, "fetch", () => new Promise(resolve => requests.push(resolve)));
  t.mock.method(globalThis, "setInterval", () => 1);
  t.mock.method(globalThis, "clearInterval", () => {});
  dispose = watchApplicationReady({endpoint:"http://127.0.0.1:9", application:"host", register() {
    active++; calls++;
    return () => {active--; dispose();};
  }});
  t.after(dispose);
  requests[0](ready()); await flush();
  assert.equal(calls, 1); assert.equal(active, 0);
});
