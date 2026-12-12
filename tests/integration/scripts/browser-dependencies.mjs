// prepare.py copies this directory into a workspace beside repos/. The nested
// suite runs from the selected Core itself. Neither layout requires a specific cwd.
import { existsSync } from "node:fs";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const suite = new URL("../", import.meta.url);
const prepared = existsSync(new URL("repos/fpl-core/package.json", suite));
const core = new URL(prepared ? "repos/fpl-core/" : "../../", suite);
export const workspaceRoot = fileURLToPath(new URL("../../", core));
export const coreRequire = createRequire(new URL("package.json", core));
export function browserTools() {
  return createRequire(new URL("../presentation-workshop/web/package.json", core))("@playwright/test");
}
