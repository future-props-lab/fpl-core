/** Load the actual Core connector; bridge credentials must come from the native provider. */
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import * as corePlugin from "@dsh-plugin-fpl/dsh-core";
export function apply(ctx) {
  const milestones = [];
  ctx.inject(["credentials", "typert"], (scope) => {
    const fiber = scope.plugin(corePlugin, {
      endpoint: process.env.FPL_NATIVE_CORE_ORIGIN,
      manageService: false,
      runtimeRoot: join(process.env.FPL_HARNESS_PROFILE, "core-runtime"),
    });
    scope.inject(["dshCore"], (ready) => {
      void (async () => {
        milestones.push("actual Core plugin loaded");
        const fixture = JSON.parse(
          await readFile(process.env.FPL_NATIVE_MANIFEST, "utf8"),
        )._core;
        const cookies = fixture.cookies,
          csrf = cookies.core_csrf || "";
        const response = await fetch(fixture.origin + "/v1/bridges", {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Origin: fixture.origin,
            Cookie: Object.entries(cookies)
              .map(([key, value]) => key + "=" + value)
              .join("; "),
            "X-Core-CSRF": csrf,
            "X-CSRF-Token": csrf,
          },
          body: JSON.stringify({ name: "Isolated actual Harness" }),
        });
        assert.equal(
          response.status,
          200,
          "Native Core bridge pairing unavailable: HTTP " + response.status,
        );
        const paired = await response.json();
        assert.equal(typeof paired.token, "string");
        milestones.push("provider-issued bridge credential");
        const configured = await ready.dshCore.invoke({
          method: "credential.set",
          params: { value: paired.token },
        });
        assert(configured.ok);
        const catalog = await ready.dshCore.capabilities();
        assert(catalog && typeof catalog === "object");
        milestones.push("authenticated Core WebSocket RPC");
        await fiber.dispose();
        assert.equal(
          (await fetch(fixture.origin + "/ready")).status,
          200,
          "Core stopped on plugin detach",
        );
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify(
            {
              passed: true,
              host:
                "real DSH " + (process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5"),
              provider: "native Go Core",
              lifecycle: "external fixture",
              milestones,
              credentialsInReport: false,
            },
            null,
            2,
          ),
        );
        process.exit(0);
      })().catch(async (error) => {
        await writeFile(
          process.env.FPL_HARNESS_REPORT,
          JSON.stringify({ passed: false, milestones, error: error.stack }),
        );
        process.exit(1);
      });
    });
  });
}
