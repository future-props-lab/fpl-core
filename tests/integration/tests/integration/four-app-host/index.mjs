/** Real Harness host and tool executor; synthetic HTTP providers and lifecycle port. */
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { join } from "node:path";
import { Service } from "@deepseek-ai/cordis";
import { registerNativeTools } from "@dsh-plugin-fpl/dsh-core/native-tools";
const applications = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
];
export function apply(ctx) {
  const calls = [],
    events = [],
    servers = [];
  class Bridge extends Service {
    constructor(ctx) {
      super(ctx, "dshCore", true);
    }
    registerApplication(app) {
      events.push({ kind: "application", id: app.id });
      return () => events.push({ kind: "unregister", id: app.id });
    }
    registerNativeTools(scope, specs, request) {
      return registerNativeTools(scope, specs, request);
    }
    manageLocalService(options) {
      assert(options.keepRunningOnDispose);
      return {
        async start() {
          events.push({ kind: "start", id: options.id });
        },
        async dispose() {
          events.push({ kind: "detach", id: options.id });
        },
        async stop() {
          assert.fail("plugin stopped application");
        },
      };
    }
  }
  ctx.plugin(Bridge);
  ctx.inject(["tools", "agents", "dshCore", "sessions"], (scope) => {
    void (async () => {
      const fibers = [];
      for (const app of applications) {
        const server = createServer((req, res) => {
          res.setHeader("Content-Type", "application/json");
          if (req.url === "/ready")
            return res.end(
              JSON.stringify({ status: "ready", application: "dsh-" + app }),
            );
          if (req.headers.authorization !== "Bearer synthetic-" + app) {
            res.writeHead(403).end("{}");
            return;
          }
          assert(
            req.url.startsWith("/v1/" + app + "/"),
            "wrong application route",
          );
          calls.push({ app, method: req.method, path: req.url });
          res.end(
            JSON.stringify(
              app === "thought-workshop"
                ? []
                : app === "presentation-workshop"
                  ? { items: [], total: 0 }
                  : { items: [] },
            ),
          );
        });
        await new Promise((resolve, reject) => {
          server.once("error", reject);
          server.listen(0, "127.0.0.1", resolve);
        });
        servers.push(server);
        const endpoint = "http://127.0.0.1:" + server.address().port,
          file = join(process.env.FPL_HARNESS_WORK, app + ".json");
        await writeFile(
          file,
          JSON.stringify({ endpoint, token: "synthetic-" + app }),
          { mode: 0o600 },
        );
        const plugin = await import("@dsh-plugin-fpl/dsh-" + app);
        fibers.push(scope.plugin(plugin, { endpoint, credentialFile: file }));
      }
      const specs = {};
      for (const app of applications) {
        const tools = JSON.parse(
          await readFile(
            join(
              process.env.FPL_HARNESS_PROFILE,
              "node_modules/@dsh-plugin-fpl/dsh-" +
                app +
                "/src/native-tools.json",
            ),
            "utf8",
          ),
        );
        specs[app] = tools.find(
          (t) =>
            t.method === "GET" &&
            (t.path.endsWith("/projects") ||
              t.path.endsWith("/knowledge-bases")),
        );
        assert(specs[app], app + " read contract");
      }
      for (
        let attempt = 0;
        !applications.every((app) => scope.tools.get(specs[app].name));
        attempt++
      ) {
        assert(attempt < 100, "registration timeout");
        await new Promise((r) => setTimeout(r, 30));
      }
      assert.equal(
        events.filter((e) => e.kind === "start").length,
        0,
        "activation must not start services",
      );
      let handle;
      for (let attempt = 0; !handle; attempt++) {
        try {
          handle = await scope.agents.create({
            sessionId: "four-apps-acceptance-" + Date.now(),
            meta: { cwd: process.env.FPL_HARNESS_WORK },
          });
        } catch (e) {
          if (attempt > 100) throw e;
          await new Promise((r) => setTimeout(r, 30));
        }
      }
      handle.agent.session.append("turn/start", { turn: 1 });
      let step = 0;
      for (const app of applications) {
        handle.agent.session.append("step/start", { turn: 1, step: ++step });
        const result = await scope.tools.execute({
          log: { turn: 1, step },
          agent: handle.agent,
          calls: [
            {
              type: "tool-call",
              id: "fixture-" + step,
              name: specs[app].name,
              arguments: "{}",
            },
          ],
          signal: AbortSignal.timeout(10000),
        });
        assert.equal(
          result.results[0].result.isError,
          false,
          app + ": " + JSON.stringify(result.results[0].result),
        );
        handle.agent.session.append("step/end", { turn: 1, step });
      }
      assert.deepEqual(
        events
          .filter((e) => e.kind === "start")
          .map((e) => e.id)
          .sort(),
        applications.map((app) => "dsh-" + app).sort(),
        "each first request starts only its own service",
      );
      for (const fiber of fibers.reverse()) await fiber.dispose();
      assert.equal(events.filter((e) => e.kind === "detach").length, 4);
      for (const server of servers)
        assert(server.listening, "provider stopped on plugin detach");
      assert.deepEqual(
        [...new Set(calls.map((c) => c.app))].sort(),
        [...applications].sort(),
      );
      handle.agent.session.append("turn/end", {
        turn: 1,
        reason: { kind: "completed" },
      });
      await scope.sessions?.flush(handle.agent.session);
      await writeFile(
        process.env.FPL_HARNESS_REPORT,
        JSON.stringify(
          {
            passed: true,
            host:
              "real DSH " + (process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5"),
            providers: "synthetic HTTP",
            lifecycle: "injected port",
            calls,
            events,
          },
          null,
          2,
        ),
      );
      for (const server of servers) server.close();
      process.exit(0);
    })().catch(async (error) => {
      await writeFile(
        process.env.FPL_HARNESS_REPORT,
        JSON.stringify({ passed: false, error: error.stack }),
      );
      process.exit(1);
    });
  });
}
