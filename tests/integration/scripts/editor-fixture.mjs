import { lstat } from "node:fs/promises";
import { basename, dirname, resolve } from "node:path";

// Only use direct children of this fixture. A lexical prefix check would also
// accept "../" traversal, nested files and links to an unrelated data root.
export async function assertEditorFixture(manifest, application, fixture) {
  const root = dirname(resolve(manifest));
  const { binary, dataRoot } = fixture?.control ?? {};
  if (
    !/^[a-z][a-z0-9-]+$/.test(application) ||
    !/^http:\/\/127\.0\.0\.1:\d+$/.test(fixture?.origin) ||
    typeof binary !== "string" ||
    !/^fpl-[a-z-]+$/.test(basename(binary)) ||
    binary !== resolve(root, basename(binary)) ||
    dataRoot !== resolve(root, application) ||
    !(await lstat(binary)).isFile() ||
    !(await lstat(dataRoot)).isDirectory()
  ) throw Error("Requires owned synthetic fixture");
}

// Restarts and stop/status commands must use the same engine selection as init.
// The manifest supplies only portable engine paths, never HOME, PATH or secrets.
export function editorEnvironment(control, inherited = process.env) {
  const engine = /^FPL_(?!TEST_)[A-Z_]+_ENGINE_(?:PYTHON|SCRIPT|TOOL_DIRECTORY)$/;
  const env = Object.fromEntries(Object.entries(inherited).filter(([key]) =>
    !key.startsWith("FPL_TEST_") && !engine.test(key)));
  for (const [key, value] of Object.entries(control.environment ?? {})) {
    if (engine.test(key)) env[key] = value;
  }
  return env;
}
