import assert from "node:assert/strict";
import test from "node:test";
import { resolve } from "node:path";
import { build } from "esbuild";

async function bundle(contents) {
  const result = await build({
    stdin: {
      contents,
      resolveDir: resolve(
        import.meta.dirname,
        "../packages/js/design/assistant-runtime",
      ),
    },
    bundle: true,
    platform: "browser",
    format: "esm",
    write: false,
    metafile: true,
    define: { "process.env.NODE_ENV": '"production"' },
  });
  return {
    inputs: Object.keys(result.metafile.inputs),
    load: () =>
      import(
        "data:text/javascript;base64," +
          Buffer.from(result.outputFiles[0].contents).toString("base64")
      ),
  };
}

test("the static entry has no runtime imports, and Pixi stays outside the existing avatar factory", async () => {
  const still = await bundle(
    'export * from "@fpl/assistant-runtime/avatar-static"',
  );
  assert.deepEqual(
    still.inputs.filter((x) => x !== "<stdin>").map((x) => x.split("/").at(-1)),
    ["avatarStatic.ts"],
  );
  assert.deepEqual(Object.keys(await still.load()), ["renderStaticPose"]);
  const avatar = await bundle('export * from "@fpl/assistant-runtime/avatar"');
  assert.ok(
    !avatar.inputs.some((file) =>
      /pixi\.js|avatarPixi|avatarStatic/.test(file),
    ),
  );
});

const graphics = bundle(
  'export * from "@fpl/assistant-runtime/avatar-pixi"; export {Texture} from "pixi.js"',
).then((result) => result.load());
const triangle = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 0, y: 1 },
];
const part = (id, maskId) => ({
  id,
  assetId: "white",
  visible: true,
  opacity: 1,
  triangles: [0, 1, 2],
  uvs: triangle,
  worldVertices: triangle,
  maskId,
});

test("all real Pixi copies of a shared hidden mask follow pose changes and release private buffers", async () => {
  const { Texture, pixiAvatarRenderer } = await graphics;
  const mask = { ...part("mask"), visible: false };
  const scene = pixiAvatarRenderer.createPoseMeshes(
    [part("a", "mask"), part("b", "mask"), mask],
    new Map([["white", Texture.WHITE]]),
  );
  const children = scene.container.children;
  assert.equal(children.length, 5);
  const geometries = children.map((child) => child.geometry);
  try {
    scene.update([
      {
        ...mask,
        opacity: 0.6,
        worldVertices: triangle.map(({ x, y }) => ({ x: x + 2, y })),
      },
    ]);
    const copies = children.filter((child) => child.alpha === 0.6);
    assert.deepEqual(
      copies.map((mesh) => mesh.visible),
      [true, true, false],
    );
    for (const mesh of copies)
      assert.deepEqual([...mesh.geometry.positions], [2, 0, 3, 0, 2, 1]);
    assert.equal(children[1].effects[0].mask, copies[0]);
    assert.equal(children[3].effects[0].mask, copies[1]);
  } finally {
    scene.container.destroy({ children: true });
  }
  assert.ok(geometries.every((geometry) => !geometry.buffers));
  assert.equal(Texture.WHITE.destroyed, false);
});

test("a cyclic mask stops assembly and cleans already-created meshes without destroying shared textures", async (t) => {
  const { Texture, pixiAvatarRenderer } = await graphics;
  const textures = new Map([["white", Texture.WHITE]]);
  const sample = pixiAvatarRenderer.createPoseMeshes([part("probe")], textures);
  const geometry = sample.container.children[0].geometry;
  const dispose = t.mock.method(Object.getPrototypeOf(geometry), "destroy");
  try {
    assert.throws(
      () =>
        pixiAvatarRenderer.createPoseMeshes(
          [part("base"), part("a", "b"), part("b", "a")],
          textures,
        ),
      /循环/,
    );
    assert.equal(dispose.mock.callCount(), 1);
    assert.deepEqual(dispose.mock.calls[0].arguments, [true]);
    assert.equal(Texture.WHITE.destroyed, false);
  } finally {
    sample.container.destroy({ children: true });
  }
});
