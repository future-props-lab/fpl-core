import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
test("Core exports the declaration actually consumed by Web and core-client", (t) => {
  const declaration = "contracts/http/openapi.d.ts";
  const canonical = "contracts/http/openapi.json";
  const client = "packages/js/sdk/core-client";
  const python = "engines/agent/sdk/src/future_props_lab/generated";
  assert.equal(
    realpathSync(join(root, "web/src/generated/api.ts")),
    realpathSync(join(root, declaration)),
  );
  const dir = mkdtempSync(join(tmpdir(), "fpl-contract-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  for (const f of [
    canonical,
    "scripts/export_contracts.py",
    "scripts/contracts/generate_sdk.py",
    client + "/build.mjs",
    python + "/models.py",
    python + "/resources/models.py",
    python + "/resources/testing.py",
  ]) {
    mkdirSync(dirname(join(dir, f)), { recursive: true });
    copyFileSync(join(root, f), join(dir, f));
  }
  mkdirSync(join(dir, "web/src/generated"), { recursive: true });
  mkdirSync(join(dir, "web/node_modules"));
  symlinkSync(
    resolve(root, "web/node_modules/openapi-typescript"),
    join(dir, "web/node_modules/openapi-typescript"),
    "dir",
  );
  execFileSync("python3", ["scripts/export_contracts.py"], { cwd: dir });
  assert.ok(existsSync(join(dir, declaration)), "missing shared declaration");
  assert.equal(
    existsSync(join(dir, "contracts/http/api.ts")),
    false,
    "stale parallel output",
  );
  execFileSync(process.execPath, [client + "/build.mjs"], { cwd: dir });
  assert.ok(
    readFileSync(join(dir, client, "schema.d.ts")).equals(
      readFileSync(join(root, declaration)),
    ),
    "Regenerate contracts/http/openapi.d.ts with pnpm contracts:generate",
  );
});
