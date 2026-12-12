import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { build } from "esbuild";

test("frame helpers and picker keyboard entries do not import UI or network runtimes", async () => {
  for (const entry of ["frame-export/index.ts", "controls/pickerKeyboard.ts"]) {
    const result = await build({
      entryPoints: [
        resolve(import.meta.dirname, "../packages/js/design", entry),
      ],
      bundle: true,
      write: false,
      metafile: true,
      platform: "browser",
      format: "esm",
    });
    assert.equal(Object.keys(result.metafile.inputs).length, 1);
    assert.deepEqual(
      result.metafile.outputs[Object.keys(result.metafile.outputs)[0]].imports,
      [],
    );
    const module = await import(
      "data:text/javascript;base64," +
        Buffer.from(result.outputFiles[0].text).toString("base64")
    );
    if (entry.startsWith("frame-export")) {
      assert.equal(module.formatFramePlaybackTime(1.125), "00:00:01.125");
      assert.equal(
        module.formatFramePlaybackTime(359999.9999),
        "100:00:00.000",
      );
      assert.equal(
        module.buildFrameFileName("scene", "jpeg", 1.125, true),
        "scene_00-00-01-125.jpg",
      );
    } else assert.equal(typeof module.keepPickerEscapeLocal, "function");
  }
});
