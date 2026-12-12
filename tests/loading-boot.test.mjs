import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { build } from "esbuild";

test("the public boot and CSS entry points are independent of React, transport and private artwork", async () => {
  const { metafile, outputFiles } = await build({
    stdin: {
      contents: `
        import { startBootLoading, startWorkshop } from "@fpl/loading/boot";
        import "@fpl/loading/styles.css";
        startBootLoading();
        startWorkshop({ loadCore: async () => {}, loadWorkshop: async () => {} });
      `,
      resolveDir: resolve(import.meta.dirname, "../web"),
    },
    bundle: true,
    metafile: true,
    write: false,
    outdir: "dist",
    platform: "browser",
    format: "esm",
  });

  const inputs = Object.keys(metafile.inputs).map((path) =>
    path.replaceAll("\\", "/"),
  );
  assert.ok(inputs.some((path) => path.endsWith("/boot.ts")));
  assert.ok(
    inputs.every(
      (path) =>
        path === "<stdin>" ||
        path.endsWith("/boot.ts") ||
        path.endsWith(".css"),
    ),
    inputs.join("\n"),
  );
  const css = outputFiles.find((file) => file.path.endsWith(".css"));
  assert.match(css.text, /\.fpl-loading-scene/);
  assert.match(css.text, /\.fpl-loading-copy/);
  assert.match(css.text, /prefers-reduced-motion/);
  for (const output of outputFiles)
    assert.doesNotMatch(output.text, /\/brand\/|@import\s/);
});
