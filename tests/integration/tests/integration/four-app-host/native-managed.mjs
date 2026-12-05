/** Actual packed Host: fresh native install, user browser consent, then four independent tools. */
import assert from "node:assert/strict";
import { readFile, writeFile, rename, stat } from "node:fs/promises";
import { join } from "node:path";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import * as corePlugin from "@dsh-plugin-fpl/dsh-core";
const apps = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
];
const origins = JSON.parse(
  await readFile(process.env.FPL_NATIVE_INSTALL_MANIFEST, "utf8"),
);
const progress = process.env.FPL_NATIVE_HOST_PROGRESS,
  reply = process.env.FPL_NATIVE_BROWSER_REPLY;
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function publish(path, value) {
  await writeFile(path + ".tmp", JSON.stringify(value), { mode: 0o600 });
  await rename(path + ".tmp", path);
}
async function browser(phase, value) {
  await publish(progress, { phase, ...value });
  for (let n = 0; n < 1200; n++) {
    const result = await readFile(reply, "utf8").then(JSON.parse, () => null);
    if (result?.phase === "failed")
      throw new Error(
        "Browser validation failed; inspect the sanitized browser evidence",
      );
    if (result?.phase === phase) return result;
    await delay(100);
  }
  throw new Error("Browser confirmation timed out: " + phase);
}
export function apply(ctx) {
  ctx.inject(["credentials", "typert"], (scope) => {
    const core = scope.plugin(corePlugin, {
      endpoint: origins.core,
      runtimeRoot: join(process.env.FPL_HARNESS_PROFILE, "core-runtime"),
    });
    scope.inject(
      ["tools", "agents", "dshCore", "sessions", "attachments"],
      (ready) => {
        void (async () => {
          const milestones = [],
            fibers = [],
            controls = [];
          let agent;
          const runtime = ready.dshCore.runtime;
          const invoke = async (method, params = {}) => {
            const r = await ready.dshCore.invoke({ method, params });
            assert(r.ok, r.error?.message || method + " failed");
            return r.value;
          };
          async function remember() {
            controls.length = 0;
            for (const id of ["core", ...apps.map((app) => "dsh-" + app)]) {
              const record = await runtime.record(id);
              if (record?.native && (id === "core" || record.account))
                controls.push({
                  id,
                  ...(await runtime.launchOptions(id)).nativeGo,
                });
            }
            await publish(
              join(
                process.env.FPL_HARNESS_WORK,
                "private-native-controls.json",
              ),
              controls,
            );
          }
          async function cleanup() {
            if (!controls.length) await remember().catch(() => {});
            for (const c of [...controls].reverse()) {
              const result = await promisify(execFile)(
                c.executable,
                ["stop", "--data-root", c.dataRoot],
                { env: { ...process.env, ...c.environment }, timeout: 50000 },
              );
              const stopped = JSON.parse(result.stdout);
              assert.equal(
                stopped.running,
                false,
                c.id + " stop not confirmed",
              );
              assert.equal(stopped.ready, false);
              assert.equal(stopped.pid, 0);
            }
          }
          try {
            for (const app of apps) {
              const plugin = await import("@dsh-plugin-fpl/dsh-" + app);
              fibers.push(
                ready.plugin(plugin, {
                  endpoint: origins[app],
                  connectionFile: join(
                    process.env.FPL_HARNESS_WORK,
                    "absent-visual-connection.json",
                  ),
                  bindingDirectory: join(
                    process.env.FPL_HARNESS_WORK,
                    "bindings",
                  ),
                }),
              );
            }
            for (
              let n = 0;
              runtime.has("dsh-thought-workshop") === false;
              n++
            ) {
              assert(n < 150, "plugins not registered");
              await delay(20);
            }
            assert(
              (await runtime.status()).every((row) => row.phase === "missing"),
              "activation prepared or started a service",
            );
            milestones.push(
              "five packed plugins activate without initialization or startup",
            );
            await invoke("setup.install", { id: "core" });
            await runtime.wait("core");
            const initial = (await runtime.status()).find(
              (row) => row.id === "core",
            );
            assert.equal(
              initial.phase,
              "awaiting_authorization",
              initial.error?.message,
            );
            await remember();
            const dashboard = await invoke("setup.open");
            await browser("bootstrap", { url: dashboard.url, origins });
            for (const app of apps) {
              await invoke("setup.install", { id: "dsh-" + app });
              await runtime.wait("dsh-" + app);
              const state = (await runtime.status()).find(
                (row) => row.id === "dsh-" + app,
              );
              assert.equal(
                state.phase,
                "awaiting_authorization",
                state.error?.message,
              );
              const configuration = await runtime.configuration("dsh-" + app);
              assert.equal(
                await stat(configuration.stateRoot).then(
                  () => true,
                  () => false,
                ),
                false,
              );
            }
            milestones.push(
              "explicit Core install only; four applications remain program-only before approval",
            );
            const authorization = await invoke("setup.authorize.begin", {
              ids: apps.map((app) => "dsh-" + app),
            });
            await browser("authorization", { url: authorization.url });
            const connected = await invoke("setup.authorize.finish");
            assert.equal(connected.status, "ready");
            assert(
              connected.applications.every(
                (app) => app.dsh_authorization === "pending",
              ),
            );
            await remember();
            for (const app of apps) {
              const c = await runtime.configuration("dsh-" + app);
              assert.equal(
                await stat(c.credentialFile).then(
                  () => true,
                  () => false,
                ),
                false,
              );
              await invoke("setup.start", { id: "dsh-" + app });
            }
            await browser("applications", { origins });
            milestones.push(
              "real first administrator, browser Host approval and four separate in-app DSH consents",
            );
            await ready.dshCore.capabilities();
            for (let n = 0; !agent; n++) {
              try {
                agent = await ready.agents.create({
                  sessionId: "managed-native-" + Date.now(),
                  meta: { cwd: process.env.FPL_HARNESS_WORK },
                });
              } catch (error) {
                if (n > 100) throw error;
                await delay(30);
              }
            }
            agent.agent.session.append("turn/start", { turn: 1 });
            for (const [index, app] of apps.entries()) {
              const specs = JSON.parse(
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
              const spec = specs.find(
                (row) =>
                  row.method === "GET" &&
                  row.path.endsWith(
                    app === "thought-workshop"
                      ? "/knowledge-bases"
                      : "/projects",
                  ),
              );
              assert(spec);
              for (let n = 0; !ready.tools.get(spec.name); n++) {
                assert(n < 150, "tool not registered");
                await delay(20);
              }
              const step = index + 1;
              agent.agent.session.append("step/start", { turn: 1, step });
              const result = await ready.tools.execute({
                log: { turn: 1, step },
                agent: agent.agent,
                calls: [
                  {
                    type: "tool-call",
                    id: "native-install-" + step,
                    name: spec.name,
                    arguments: "{}",
                  },
                ],
                signal: AbortSignal.timeout(15000),
              });
              assert.equal(
                result.results[0].result.isError,
                false,
                app + " actual tool failed",
              );
              agent.agent.session.append("step/end", { turn: 1, step });
            }
            await browser("verified", { origins });
            milestones.push(
              "real Core WebSocket and all four independent native tools succeed",
            );
            for (const fiber of fibers.reverse()) await fiber.dispose();
            await browser("detached", { origins });
            agent.agent.session.append("turn/end", {
              turn: 1,
              reason: { kind: "completed" },
            });
            await ready.sessions.flush(agent.agent.session);
            await core.dispose();
            for (const origin of Object.values(origins))
              assert.equal(
                (await fetch(origin + "/ready")).status,
                200,
                "detachment stopped a provider",
              );
            milestones.push(
              "detaching all plugins leaves all five native providers ready",
            );
            await cleanup();
            milestones.push(
              "all five provider CLIs confirm stopped with no active PID",
            );
            await publish(progress, { phase: "finished" });
            await publish(process.env.FPL_HARNESS_REPORT, {
              passed: true,
              host: "real DSH " + process.env.FPL_HARNESS_VERSION,
              lifecycle: "packed native managed install",
              applications: apps,
              milestones,
              modelCalls: 0,
              credentialsInReport: false,
            });
            process.exit(0);
          } catch (error) {
            await cleanup().catch(() =>
              milestones.push("provider cleanup needs attention"),
            );
            await publish(progress, { phase: "failed" });
            await publish(process.env.FPL_HARNESS_REPORT, {
              passed: false,
              milestones,
              error: String(error),
              modelCalls: 0,
            });
            process.exit(1);
          }
        })();
      },
    );
  });
}
