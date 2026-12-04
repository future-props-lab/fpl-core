/** Deliberately delayed transport; no business service or model is executed. */
import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { WebSocketServer } from "ws";
import { Context } from "@deepseek-ai/cordis";
import { DshCore } from "../lib/index.js";
const deferred = () => {
  let resolve;
  const promise = new Promise((r) => (resolve = r));
  return { promise, resolve };
};
test("a delayed old removal cannot erase the replacement application registration", async (t) => {
  const server = createServer(),
    ws = new WebSocketServer({ server }),
    catalog = new Map(),
    removal = deferred(),
    release = deferred();
  const calls = [];
  ws.on("connection", (socket) =>
    socket.on("message", async (bytes) => {
      const request = JSON.parse(bytes.toString());
      if (!request.id) return;
      const { method, params = {} } = request;
      calls.push(method);
      let result = {};
      if (method === "hello") result = { features: ["application-catalog"] };
      if (method === "applications.sync") {
        catalog.clear();
        for (const app of params.applications) catalog.set(app.id, app);
      }
      if (method === "application.register") catalog.set(params.id, params);
      if (method === "application.unregister") {
        removal.resolve();
        await release.promise;
        catalog.delete(params.id);
      }
      if (socket.readyState === 1)
        socket.send(JSON.stringify({ jsonrpc: "2.0", id: request.id, result }));
    }),
  );
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const ctx = new Context();
  ctx.provide("credentials", {
    resolve: async () => ({ value: "synthetic-transport-proof" }),
    set: async () => {},
  });
  ctx.provide("typert", { register: () => () => {} });
  let service;
  const fiber = ctx.plugin({
    inject: ["credentials", "typert"],
    apply(scope) {
      service = new DshCore(scope, {
        endpoint: "http://127.0.0.1:" + server.address().port,
      });
    },
  });
  await fiber;
  t.after(async () => {
    release.resolve();
    await fiber.dispose();
    for (const socket of ws.clients) socket.terminate();
    await new Promise((resolve) => ws.close(resolve));
    await new Promise((resolve) => server.close(resolve));
  });
  const remove = service.registerApplication({
    id: "thought-workshop",
    name: "Old entry",
  });
  await service.capabilities();
  remove();
  await removal.promise;
  service.registerApplication({
    id: "thought-workshop",
    name: "Replacement entry",
  });
  const settled = service.capabilities().then(() => true);
  assert.equal(
    await Promise.race([
      settled,
      new Promise((resolve) => setTimeout(() => resolve(false), 80)),
    ]),
    false,
    "a public call crossed an unconfirmed catalog removal",
  );
  release.resolve();
  await settled;
  assert.equal(catalog.get("thought-workshop")?.name, "Replacement entry");
  assert(
    calls.indexOf("application.unregister") <
      calls.lastIndexOf("application.register"),
  );
});
