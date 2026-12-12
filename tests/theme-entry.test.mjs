import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { build } from "esbuild";

test("theme preferences can be consumed without React, CSS or a browser", async () => {
  const result = await build({ entryPoints: [resolve(import.meta.dirname, "../packages/js/design/theme/preference.ts")], bundle: true, write: false, metafile: true, platform: "browser", format: "esm" });
  assert.equal(Object.keys(result.metafile.inputs).length, 1);
  assert.deepEqual(result.metafile.outputs[Object.keys(result.metafile.outputs)[0]].imports, []);
  const prefs = await import("data:text/javascript;base64," + Buffer.from(result.outputFiles[0].text).toString("base64"));
  assert.equal(prefs.THEME_KEY, "future_props_theme");
  assert.equal(prefs.loadTheme(), "light");
  assert.equal(prefs.systemTheme(), "light");
});
