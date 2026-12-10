/** Real Core plus all six packed plugins; no injected Core service or model calls. */
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
const onDemand = process.env.FPL_NATIVE_ON_DEMAND === "1";
const fixtures = JSON.parse(
  await readFile(process.env.FPL_NATIVE_MANIFEST, "utf8"),
);
const nativeConfig = (f) =>
  onDemand
    ? {
        manageService: true,
        goExecutable: f.control.binary,
        goDataRoot: f.control.dataRoot,
        goWebRoot: f.control.webRoot,
        goEnvironment: f.control.environment,
      }
    : { manageService: false };
async function control(app, action = "status") {
  const f = fixtures[app].control;
  const { stdout } = await promisify(execFile)(
    f.binary,
    [action, "--data-root", f.dataRoot],
    { timeout: 45000 },
  );
  return JSON.parse(stdout);
}
async function cleanup() {
  if (!onDemand) return;
  for (const app of [...applications].reverse())
    await control(app, "stop");
}
import * as corePlugin from "@dsh-plugin-fpl/dsh-core";
const applications = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
  "galgame-workshop",
  "audio-annotation",
];
export function apply(ctx) {
  const milestones = [];
  ctx.inject(["credentials", "typert"], (scope) => {
    const core = scope.plugin(corePlugin, {
      runtimeRoot: join(process.env.FPL_HARNESS_PROFILE, "core-runtime"),
    });
    scope.inject(
      ["tools", "agents", "dshCore", "sessions", "attachments"],
      (ready) => {
        void (async () => {
          if (onDemand) for (const app of applications)
            assert.equal((await control(app)).running,false,"activation started "+app);
          const fibers = [],
            specs = [];
          for (const app of applications) {
            const plugin = await import("@dsh-plugin-fpl/dsh-" + app),
              f = fixtures[app];
            assert(f.origin, "native fixture " + app);
            fibers.push(
              ready.plugin(plugin, {
                endpoint: f.origin,
                credentialFile: f.credentialFile,
                ...nativeConfig(f),
                bindingDirectory: join(
                  process.env.FPL_HARNESS_WORK,
                  "bindings",
                ),
              }),
            );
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
            specs.push(
              tools.find(
                (s) =>
                  s.method === "GET" &&
                  s.path.endsWith(
                    app === "thought-workshop"
                      ? "/knowledge-bases"
                      : "/projects",
                  ),
              ),
            );
          }
          for (
            let attempt = 0;
            !specs.every((spec) => ready.tools.get(spec.name));
            attempt++
          ) {
            assert(attempt < 150, "native tools did not register");
            await new Promise((r) => setTimeout(r, 20));
          }
          if (onDemand)
            for (const app of applications)
              assert.equal(
                (await control(app)).running,
                false,
                "registering tools started " + app,
              );
          let handle;
          for (let attempt = 0; !handle; attempt++) {
            try {
              handle = await ready.agents.create({
                sessionId: "assembled-" + Date.now(),
                meta: { cwd: process.env.FPL_HARNESS_WORK },
              });
            } catch (error) {
              if (attempt >= 100) throw error;
              await new Promise((r) => setTimeout(r, 30));
            }
          }
          handle.agent.session.append("turn/start", { turn: 1 });
          for (const [index, spec] of specs.entries()) {
            const step = index + 1;
            handle.agent.session.append("step/start", { turn: 1, step });
            const result = await ready.tools.execute({
              log: { turn: 1, step },
              agent: handle.agent,
              calls: [
                {
                  type: "tool-call",
                  id: "assembled-" + step,
                  name: spec.name,
                  arguments: "{}",
                },
              ],
              signal: AbortSignal.timeout(15000),
            });
            assert.equal(
              result.results[0].result.isError,
              false,
              applications[index] + " tool failed",
            );
            if (onDemand) {
              assert(
                (await control(applications[index])).running,
                "requested application did not start",
              );
              for (const other of applications.slice(index + 1))
                assert.equal(
                  (await control(other)).running,
                  false,
                  "unrequested app started " + other,
                );
            }
            handle.agent.session.append("step/end", { turn: 1, step });
          }
          milestones.push(
            "six independent native read tools in same actual host",
          );
          async function catalogMatches(expected) {
            for (let attempt = 0; ; attempt++) {
              const state = await ready.dshCore.invoke({method:"state",params:{}});
              assert(state.ok);
              const rows = state.value.applications;
              const registered = applications.filter((app) =>
                rows.some((row) => row.id.endsWith("-" + app)),
              );
              if (JSON.stringify(registered) === JSON.stringify(expected))
                return registered;
              assert(
                attempt < 100,
                "Core application catalog differs: " + registered.join(","),
              );
              await new Promise((r) => setTimeout(r, 30));
            }
          }
          await catalogMatches(applications);
          milestones.push("Core registered all six independent applications");
          await fibers[0].dispose();
          await catalogMatches(applications.slice(1));
          assert.equal(
            (await fetch(fixtures[applications[0]].origin + "/ready")).status,
            200,
          );
          milestones.push(
            "detaching one plugin retains other registrations and its Go application",
          );
          for (const fiber of fibers.slice(1).reverse()) await fiber.dispose();
          await catalogMatches([]);
          handle.agent.session.append("turn/end", {
            turn: 1,
            reason: { kind: "completed" },
          });
          await ready.sessions.flush(handle.agent.session);
          await core.dispose();
          for (const app of applications)
            assert.equal(
              (await fetch(fixtures[app].origin + "/ready")).status,
              200,
              app + " stopped on detach",
            );
          milestones.push(
            "detaching all plugins keeps all six native applications ready",
          );
          await writeFile(
            process.env.FPL_HARNESS_REPORT,
            JSON.stringify(
              {
                passed: true,
                host:
                  "real DSH " +
                  (process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5"),
                provider: "six independent embedded Go apps",
                lifecycle: onDemand
                  ? "actual Core manager and provider-owned native CLI on demand"
                  : "actual Core manager in external-process mode",
                milestones,
                applications,
                modelCalls: 0,
                credentialsInReport: false,
              },
              null,
              2,
            ),
          );
          await cleanup();
          process.exit(0);
        })().catch(async (error) => {
          await cleanup().catch((cleanupError) =>
            milestones.push("cleanup failed: " + cleanupError.message),
          );
          await writeFile(
            process.env.FPL_HARNESS_REPORT,
            JSON.stringify({ passed: false, milestones, error: error.stack }),
          );
          process.exit(1);
        });
      },
    );
  });
}
