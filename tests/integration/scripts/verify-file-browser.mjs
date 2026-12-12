// Keep the CLI available from both combinations. Each product uses the same
// Go setup and trace checks as the TestWithProof entry point.
import { spawnSync } from "node:child_process";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { workspaceRoot } from "./browser-dependencies.mjs";

const products = [...new Set(process.argv.slice(2))];
const file = fileURLToPath(new URL("../tests/integration/test_file_browser_redesign.py", import.meta.url));
const env = { ...process.env };
delete env.FPL_PAGE_APPLICATION;
if (products.some(id => !/^[a-z]+(?:-[a-z]+)+$/.test(id)))
  throw Error("Expected one or more workshop names");
if (products.length === 1) env.FPL_PAGE_APPLICATION = products[0];
const targets = products.length
  ? products.map(id => `${file}::test_file_browser_rebuild[${id}]`)
  : [file];
const python = env.FPL_TEST_PYTHON || join(workspaceRoot, ".runtime/acceptance/bin/python");
const result = spawnSync(python, ["-B", "-m", "pytest", "-q", "-s", ...targets], {
  cwd: workspaceRoot,
  env,
  stdio: "inherit",
});
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
