/** Isolated packed-plugin acceptance. Mounted by a headless Harness profile, without a web server. */
import assert from "node:assert/strict";
import { Service } from "@deepseek-ai/cordis";
import { registerNativeTools } from "@dsh-plugin-fpl/dsh-core/native-tools";
import { createServer } from "node:http";
import { writeFile, mkdir } from "node:fs/promises";
import { createHash } from "node:crypto";

export function apply(ctx) {
  class Bridge extends Service {
    constructor(ctx) {
      super(ctx, "dshCore", true);
    }
    registerNativeTools(scope, specs, request) {
      return registerNativeTools(scope, specs, request);
    }
    registerApplication() {
      return () => {};
    }
    manageLocalService() {
      return {
        async start() {},
        async dispose() {},
        async stop() {
          assert.fail("stopped provider");
        },
      };
    }
  }
  ctx.plugin(Bridge);
  ctx.inject(
    ["tools", "agents", "connection", "sessions", "dshCore"],
    (ctx) => {
      const requests = [];
      void (async () => {
        let writes = 0,
          lastBody;
        const mutations = () =>
          requests.filter((request) =>
            !["GET", "HEAD", "OPTIONS"].includes(request.method),
          );
        const server = createServer(async (req, res) => {
          // Observe attempts before authentication or routing: a 401/404 write
          // is still an attempted replay and must not disappear from evidence.
          const audit = { method: req.method, path: req.url, status: null };
          requests.push(audit);
          res.once("finish", () => {
            audit.status = res.statusCode;
          });
          res.setHeader("Content-Type", "application/json");
          if (
            req.headers.authorization !== "Bearer isolated-approval-fixture"
          ) {
            res.writeHead(401).end("{}");
            return;
          }
          if (
            req.method === "GET" &&
            req.url === "/v1/visual-workshop/projects/legacy-project"
          )
            return res.end(
              JSON.stringify({
                id: "legacy-project",
                title: "Legacy",
                kind: "canvas",
                status: "draft",
                revision: 0,
                created_at: "2026-11-27",
                updated_at: "2026-11-27",
              }),
            );
          if (
            req.method === "POST" &&
            req.url === "/v1/visual-workshop/projects"
          ) {
            let body = "";
            for await (const chunk of req) body += chunk;
            lastBody = JSON.parse(body);
            writes++;
            res.end(
              JSON.stringify({
                id: "fixture-project",
                ...lastBody,
                status: "draft",
                revision: 0,
                created_at: "2026-11-27",
                updated_at: "2026-11-27",
              }),
            );
            return;
          }
          res.writeHead(404).end("{}");
        });
        await new Promise((resolve, reject) => {
          server.once("error", reject);
          server.listen(0, "127.0.0.1", resolve);
        });
        ctx.effect(() => () => new Promise((resolve) => server.close(resolve)));
        const endpoint = "http://127.0.0.1:" + server.address().port;
        const credentialFile = process.env.FPL_HARNESS_WORK + "/plugin.json";
        await writeFile(
          credentialFile,
          JSON.stringify({ endpoint, token: "isolated-approval-fixture" }),
          { mode: 0o600 },
        );
        const connector = await import("@dsh-plugin-fpl/dsh-visual-workshop");
        ctx.plugin(connector, {
          endpoint,
          credentialFile,
          manageService: false,
          bindingDirectory: process.env.FPL_HARNESS_WORK + "/bindings",
        });
        for (let i = 0; !ctx.tools.get("fpl_visual_create_project"); i++) {
          if (i > 100) throw Error("registration timeout");
          await new Promise((r) => setTimeout(r, 20));
        }
        let handle;
        for (let i = 0; i < 100; i++) {
          try {
            handle = await ctx.agents.create({
              sessionId: "approval-fixture-" + Date.now(),
              meta: { cwd: process.cwd() },
            });
            break;
          } catch {
            await new Promise((r) => setTimeout(r, 30));
          }
        }
        assert(handle, "agent factory available");
        const events = [];
        ctx.on("session/event", (session, event) => {
          if (session.id === handle.agent.session.id) events.push(event);
        });
        handle.agent.session.append("turn/start", { turn: 1 });
        const transport = ctx.connection.createSharedFetchHandler("/api");
        // Write the exact previous connector's binding format, then read it through the new root plugin.
        const identity = createHash("sha256")
          .update(endpoint + "\0isolated-approval-fixture")
          .digest("hex");
        const session = String(
          handle.agent.sessionId || handle.agent.session.id || handle.agent.id,
        );
        const key = createHash("sha256")
          .update(session + "\0" + identity)
          .digest("hex");
        const bindingDirectory = process.env.FPL_HARNESS_WORK + "/bindings";
        await mkdir(bindingDirectory, { recursive: true });
        await writeFile(
          bindingDirectory + "/" + key + ".json",
          JSON.stringify({
            project_id: "legacy-project",
            tasks: ["existing-task"],
            displayed_outputs: ["existing-output"],
          }),
          { mode: 0o600 },
        );
        handle.agent.session.append("step/start", { turn: 1, step: 0 });
        const recovered = await ctx.tools.execute({
          log: { turn: 1, step: 0 },
          agent: handle.agent,
          calls: [
            {
              type: "tool-call",
              id: "recover-legacy",
              name: "fpl_visual_binding",
              arguments: "{}",
            },
          ],
          signal: AbortSignal.timeout(10000),
        });
        const value = recovered.results[0].result;
        assert.equal(value.isError, false, JSON.stringify(value));
        const binding = value.value || JSON.parse(value.content[0].text);
        assert.equal(binding.project_id, "legacy-project");
        assert.deepEqual(binding.tasks, ["existing-task"]);
        assert.deepEqual(
          mutations(),
          [],
          "loading a legacy binding must not reissue any unknown write",
        );
        handle.agent.session.append("step/end", { turn: 1, step: 0 });
        let step = 0;
        async function attempt(action) {
          step++;
          handle.agent.session.append("step/start", { turn: 1, step });
          const before = events.length;
          const pending = ctx.tools.execute({
            log: { turn: 1, step },
            agent: handle.agent,
            calls: [
              {
                type: "tool-call",
                id: "approval-" + step,
                name: "fpl_visual_create_project",
                arguments: JSON.stringify({
                  body: { title: "Synthetic approval test", kind: "canvas" },
                }),
              },
            ],
            signal: AbortSignal.timeout(15000),
          });
          let event;
          for (let i = 0; !event; i++) {
            event = events
              .slice(before)
              .find((e) => e.type === "fpl-visual/approval-start");
            if (i > 150) throw Error("no approval event");
            if (!event) await new Promise((r) => setTimeout(r, 20));
          }
          assert.equal(writes, 0, "no mutation before human decision");
          assert.equal(
            mutations().length,
            0,
            "a failed or unauthorized write is still forbidden before approval",
          );
          const url =
            "http://127.0.0.1/api/fpl-visual-approvals?" +
            new URLSearchParams({
              id: event.data.id,
              session:
                handle.agent.sessionId ||
                handle.agent.session.id ||
                handle.agent.id,
            });
          const get = await transport.fetch(
            new Request(url),
            ctx.connection.browserPeer,
          );
          assert.equal(get.status, 200, get.ok ? "" : await get.text());
          const view = await get.json();
          view.args.body.title = "Edited in approval card";
          const response = await transport.fetch(
            new Request(url, {
              method: "POST",
              headers: { "content-type": "application/json" },
              body: JSON.stringify({
                action,
                version: view.version,
                args: view.args,
              }),
            }),
            ctx.connection.browserPeer,
          );
          assert.equal(response.status, 200, await response.text());
          const result = await pending;
          handle.agent.session.append("step/end", { turn: 1, step });
          return result.results[0].result;
        }
        const rejected = await attempt("reject");
        assert.equal(rejected.isError, true);
        assert.equal(writes, 0);
        const approved = await attempt("approve");
        assert.equal(approved.isError, false, JSON.stringify(approved));
        assert.equal(writes, 1);
        assert.equal(lastBody.title, "Edited in approval card");
        assert.deepEqual(
          mutations().map(({ method, path }) => ({ method, path })),
          [{ method: "POST", path: "/v1/visual-workshop/projects" }],
          "only the explicitly approved creation may issue a write",
        );
        const unknownTasksReplayed = mutations().some(
          ({ method, path }) =>
            method !== "POST" || path !== "/v1/visual-workshop/projects",
        );
        assert.equal(unknownTasksReplayed, false);
        handle.agent.session.append("turn/end", {
          turn: 1,
          reason: { kind: "completed" },
        });
        await ctx.sessions.flush(handle.agent.session);
        assert(
          events.some(
            (e) =>
              e.type === "fpl-visual/approval-update" &&
              e.data.status === "completed",
          ),
        );
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify(
            {
              passed: true,
              host: process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5",
              provider: "synthetic HTTP",
              legacyBindingPreserved: true,
              unknownTasksReplayed,
              providerRequests: requests,
              writes,
              editedTitle: lastBody.title,
              events: events
                .filter((e) => e.type.startsWith("fpl-visual/"))
                .map((e) => ({ type: e.type, status: e.data.status })),
            },
            null,
            2,
          ),
        );
        server.close();
        process.exit(0);
      })().catch(async (error) => {
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify({
            passed: false,
            error: error.stack,
            providerRequests: requests,
          }),
        );
        process.exit(1);
      });
    },
  );
}
