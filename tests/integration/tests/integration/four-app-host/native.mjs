/** Real packed plugin, actual DSH executor, native Go provider; generated identity only. */
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { Service } from "@deepseek-ai/cordis";
import { registerNativeTools } from "@dsh-plugin-fpl/dsh-core/native-tools";
export function apply(ctx) {
  const application = process.env.FPL_NATIVE_APPLICATION,
    events = [];
  class Bridge extends Service {
    constructor(ctx) {
      super(ctx, "dshCore", true);
    }
    registerApplication(app) {
      assert.equal(app.id, application);
      return () => events.push("unregister");
    }
    registerNativeTools(scope, specs, request) {
      return registerNativeTools(scope, specs, request);
    }
    manageLocalService(options) {
      assert(options.keepRunningOnDispose);
      return {
        async start() {
          events.push("external-request");
        },
        async dispose() {
          events.push("detach");
        },
        async stop() {
          assert.fail("stopped external provider");
        },
      };
    }
  }
  ctx.plugin(Bridge);
  ctx.inject(
    ["tools", "agents", "dshCore", "sessions", "connection"],
    (scope) => {
      void (async () => {
        const fixture = JSON.parse(
          await readFile(process.env.FPL_NATIVE_MANIFEST, "utf8"),
        )[application];
        assert(
          fixture?.origin,
          fixture?.unavailable || "missing native provider",
        );
        const plugin = await import("@dsh-plugin-fpl/dsh-" + application);
        const fiber = scope.plugin(plugin, {
          endpoint: fixture.origin,
          credentialFile: fixture.credentialFile,
          manageService: false,
          bindingDirectory: join(process.env.FPL_HARNESS_WORK, "bindings"),
        });
        const specs = JSON.parse(
          await readFile(
            join(
              process.env.FPL_HARNESS_PROFILE,
              "node_modules/@dsh-plugin-fpl/dsh-" +
                application +
                "/src/native-tools.json",
            ),
            "utf8",
          ),
        );
        const collection =
          application === "thought-workshop" ? "/knowledge-bases" : "/projects";
        const read = specs.find(
          (s) => s.method === "GET" && s.path.endsWith(collection),
        );
        const create = specs.find(
          (s) => s.method === "POST" && s.path === read.path,
        );
        for (let i = 0; !scope.tools.get(create.name); i++) {
          assert(i < 100, "registration timeout");
          await new Promise((r) => setTimeout(r, 30));
        }
        assert(
          !events.includes("external-request"),
          "activation started provider",
        );
        let handle;
        for (let i = 0; !handle; i++) {
          try {
            handle = await scope.agents.create({
              sessionId: "native-" + application + "-" + Date.now(),
              meta: { cwd: process.env.FPL_HARNESS_WORK },
            });
          } catch (e) {
            if (i > 100) throw e;
            await new Promise((r) => setTimeout(r, 30));
          }
        }
        handle.agent.session.append("turn/start", { turn: 1 });
        let step = 0;
        async function execute(spec, args) {
          const current = ++step;
          handle.agent.session.append("step/start", { turn: 1, step: current });
          const result = await scope.tools.execute({
            log: { turn: 1, step: current },
            agent: handle.agent,
            calls: [
              {
                type: "tool-call",
                id: "native-" + current,
                name: spec.name,
                arguments: JSON.stringify(args),
              },
            ],
            signal: AbortSignal.timeout(15000),
          });
          handle.agent.session.append("step/end", { turn: 1, step: current });
          const value = result.results[0].result;
          assert.equal(value.isError, false, JSON.stringify(value));
          return value.value || JSON.parse(value.content[0].text);
        }
        await execute(read, {});
        const title = "Harness native " + application;
        const body = {
          title,
          ...(application === "visual-workshop" ? { kind: "canvas" } : {}),
        };
        if (application === "presentation-workshop")
          body.document = {
            version: 4,
            width: 1280,
            height: 720,
            slides: [
              {
                id: "slide-1",
                background: "#FFFFFF",
                notes: "Native Harness",
                title: "Editable slide",
                elements: [],
              },
            ],
          };
        // Visual mutations retain the real DSH approval gate while the provider is native Go.
        const approvals = [];
        scope.on("session/event", (session, event) => {
          if (session.id === handle.agent.session.id) approvals.push(event);
        });
        const pending = execute(create, { body });
        if (application === "visual-workshop") {
          let event;
          for (let i = 0; !event; i++) {
            event = approvals.find(
              (e) => e.type === "fpl-visual/approval-start",
            );
            assert(i < 200, "approval absent");
            if (!event) await new Promise((r) => setTimeout(r, 20));
          }
          const transport = scope.connection.createSharedFetchHandler("/api");
          const url =
            "http://127.0.0.1/api/fpl-visual-approvals?" +
            new URLSearchParams({
              id: event.data.id,
              session: handle.agent.sessionId || handle.agent.session.id,
            });
          const view = await (
            await transport.fetch(
              new Request(url),
              scope.connection.browserPeer,
            )
          ).json();
          const response = await transport.fetch(
            new Request(url, {
              method: "POST",
              headers: { "content-type": "application/json" },
              body: JSON.stringify({
                action: "approve",
                version: view.version,
                args: view.args,
              }),
            }),
            scope.connection.browserPeer,
          );
          assert.equal(response.status, 200, await response.text());
        }
        const created = await pending;
        assert.equal(created.title, title);
        assert(created.id);
        const listed = await execute(read, {}),
          items = Array.isArray(listed) ? listed : listed.items;
        assert(
          items.some((p) => p.id === created.id && p.title === title),
          "write was not retained",
        );
        await fiber.dispose();
        assert.equal(events.at(-1), "detach");
        const ready = await fetch(fixture.origin + "/ready");
        assert.equal(ready.status, 200, "detach stopped app");
        handle.agent.session.append("turn/end", {
          turn: 1,
          reason: { kind: "completed" },
        });
        await scope.sessions.flush(handle.agent.session);
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify(
            {
              passed: true,
              application,
              host:
                "real DSH " + (process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5"),
              provider: "native Go",
              identity: "generated",
              lifecycle: "external fixture process; injected detach port",
              created: { id: created.id, title },
              tools: [read.name, create.name],
              events,
            },
            null,
            2,
          ),
        );
        process.exit(0);
      })().catch(async (error) => {
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify({ passed: false, application, error: error.stack }),
        );
        process.exit(1);
      });
    },
  );
}
