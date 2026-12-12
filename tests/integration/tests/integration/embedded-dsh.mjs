/** Real packed six-workshop connectors and actual library adapter; synthetic HTTP or external Go providers. */
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import * as corePlugin from "@dsh-plugin-fpl/dsh-core";
const applications = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
  "galgame-workshop",
  "audio-annotation",
];
function syntheticList(app) {
  if (app === "thought-workshop") return [];
  return app === "presentation-workshop" ? { items: [], total: 0 } : { items: [] };
}

async function syntheticProvider(app, calls, servers, specs) {
  const server = createServer((req, res) => {
    res.setHeader("Content-Type", "application/json");
    if (req.url === "/ready")
      return res.end(JSON.stringify({ status: "ready", application: "dsh-" + app }));
    if (req.headers.authorization !== "Bearer synthetic-" + app) {
      res.writeHead(403).end("{}");
      return;
    }
    assert(req.url.startsWith("/v1/" + app + "/"), "wrong application route");
    assert.equal(req.method, "GET");
    const path = req.url.split("?")[0];
    assert.equal(path, specs[app].read.path);
    calls.push({ app, method: req.method, path });
    res.end(JSON.stringify(syntheticList(app)));
  });
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  servers.push(server);
  const endpoint = "http://127.0.0.1:" + server.address().port,
    file = join(process.env.FPL_HARNESS_WORK, app + ".json");
  await writeFile(file, JSON.stringify({ endpoint, token: "synthetic-" + app }), { mode: 0o600 });
  return { endpoint, file };
}

export function apply(ctx) {
  const calls = [],
    servers = [];
  ctx.plugin(corePlugin, { runtimeRoot: process.env.FPL_HARNESS_RUNTIME });
  const dependencies = ["tools", "agents", "dshCore", "sessions"];
  if (process.env.FPL_HARNESS_GO) dependencies.push("connection");
  ctx.inject(dependencies, (scope) => {
    void (async () => {
      let provider;
      if (process.env.FPL_HARNESS_GO) {
        const { openProviders } = await import("./embedded-go.mjs");
        provider = await openProviders(applications);
      }
      const fibers = [];
      const specs = {};
      for (const app of applications) {
        const { endpoint, file } = provider
          ? provider.connection(app)
          : await syntheticProvider(app, calls, servers, specs);
        const plugin = await import("@dsh-plugin-fpl/dsh-" + app);
        fibers.push(
          scope.plugin(plugin, {
            endpoint,
            credentialFile: file,
            manageService: false,
            connectionFile: join(process.env.FPL_HARNESS_WORK, "absent-visual-connection.json"),
            bindingDirectory: join(process.env.FPL_HARNESS_WORK, "visual-bindings"),
          }),
        );
      }
      for (const app of applications) {
        const tools = JSON.parse(
          await readFile(
            join(
              process.env.FPL_HARNESS_PROFILE,
              "node_modules/@dsh-plugin-fpl/dsh-" + app + "/src/native-tools.json",
            ),
            "utf8",
          ),
        );
        const path = "/v1/" + app + (app === "thought-workshop" ? "/knowledge-bases" : "/projects");
        const select = (method) => {
          const matches = tools.filter((tool) => tool.method === method && tool.path === path);
          assert.equal(matches.length, 1, app + " " + method + " contract");
          return matches[0];
        };
        specs[app] = { read: select("GET"), ...(provider ? { create: select("POST") } : {}) };
      }
      const expectedTools = Object.values(specs).flatMap((pair) => Object.values(pair));
      for (let attempt = 0; !expectedTools.every(({ name }) => scope.tools.get(name)); attempt++) {
        assert(attempt < 100, "registration timeout");
        await new Promise((r) => setTimeout(r, 30));
      }
      if (!provider) assert.equal(calls.length, 0, "activation must not issue business requests");
      const services = await scope.dshCore.runtime.status();
      assert.deepEqual(
        services.map((service) => service.id).sort(),
        applications.map((app) => "dsh-" + app).sort(),
      );
      for (const service of services) {
        assert.equal(service.mode, "external", "activation must not start services");
        assert.equal(service.phase, "external");
      }
      let handle;
      for (let attempt = 0; !handle; attempt++) {
        try {
          handle = await scope.agents.create({
            sessionId: "six-workshop-acceptance-" + Date.now(),
            meta: { cwd: process.env.FPL_HARNESS_WORK },
          });
        } catch (e) {
          if (attempt > 100) throw e;
          await new Promise((r) => setTimeout(r, 30));
        }
      }
      handle.agent.session.append("turn/start", { turn: 1 });
      let step = 0;
      async function execute(spec, args = {}, expectError = false) {
        handle.agent.session.append("step/start", { turn: 1, step: ++step });
        const result = await scope.tools.execute({
          log: { turn: 1, step },
          agent: handle.agent,
          calls: [
            {
              type: "tool-call",
              id: "fixture-" + step,
              name: spec.name,
              arguments: JSON.stringify(args),
            },
          ],
          signal: AbortSignal.timeout(10000),
        });
        assert.equal(result.results[0].result.isError, expectError, spec.name + " result");
        const { value } = result.results[0].result;
        handle.agent.session.append("step/end", { turn: 1, step });
        return value;
      }
      if (provider) {
        await provider.verify(scope, handle, execute, fibers, specs);
      } else {
        for (const app of applications) {
          const value = await execute(specs[app].read);
          assert.deepEqual(value, syntheticList(app), app + " read result");
          assert.equal(calls.at(-1).app, app);
          calls.at(-1).value = value;
        }
      }
      assert.equal(scope.dshCore.runtime.has("core"), false, "no standalone Core registration");
      assert.equal(
        (await scope.dshCore.invoke({ method: "state", params: {} })).value.mode,
        "embedded-applications",
      );
      for (const fiber of fibers.reverse()) await fiber.dispose();

      for (const server of servers) assert(server.listening, "provider stopped on plugin detach");
      if (!provider) {
        assert.equal(calls.length, applications.length);
        assert.deepEqual([...new Set(calls.map((c) => c.app))].sort(), [...applications].sort());
      }
      handle.agent.session.append("turn/end", {
        turn: 1,
        reason: { kind: "completed" },
      });
      await scope.sessions?.flush(handle.agent.session);
      await writeFile(
        process.env.FPL_HARNESS_REPORT,
        JSON.stringify(
          provider ? await provider.report(scope) : {
            passed: true,
            providers: "synthetic HTTP",
            lifecycle: "actual in-process DSH adapter, manageService:false",
            standaloneCoreRegistered: false,
            providersListeningAfterDetach: servers.filter((server) => server.listening).length,
            calls,
            externalServices: services.map((service) => service.id),
          },
          null,
          2,
        ),
      );
      for (const server of servers) server.close();
      process.exit(0);
    })().catch(async () => {
      await writeFile(process.env.FPL_HARNESS_REPORT, JSON.stringify({ passed: false }));
      process.exit(1);
    });
  });
}
