import assert from "node:assert/strict";
import test from "node:test";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { build } from "esbuild";
import {
  createPublicImageSources,
  imagePreviewSource,
  workshopAssets,
} from "../packages/js/design/responsive-image/sources.ts";
import { imageVariants } from "../packages/js/design/responsive-image/imageVariants.ts";

const programAsset = (path) => "/workshop" + path;

test("standard workshop icons bypass local thumbnails, including editor cutouts", () => {
  for (const base of ["/", "/workshop/"]) {
    const assets = workshopAssets("visual-workshop", base, false);
    const resolve = createPublicImageSources({ ...assets, base, variants: imageVariants });
    for (const image of [assets.brandAsset, assets.cutoutAsset]) {
      assert.deepEqual(resolve(image), { src: base + "app-icon.svg" });
    }
    assert.equal(assets.programAsset("/providers/example.svg"), base + "providers/example.svg");
    const local = workshopAssets("visual-workshop", base, true);
    assert.equal(local.brandAsset, base + "brand/visual-workshop-mark.png");
    assert.equal(local.cutoutAsset, base + "brand/visual-workshop-mark-cutout.png");
    assert.match(resolve(local.cutoutAsset).src, /brand\/thumbnails\/visual-workshop-mark-cutout-/);
  }
});
const sources = createPublicImageSources({
  base: "/workshop/",
  programAsset,
  variants: {
    "/brand/a": { 128: "/mid.webp", 256: "/large.webp", 64: "/small.webp" },
    "/brand/b": {
      0: "/zero",
      "-9": "/negative",
      "09": "/invalid",
      128: "",
      bad: "/unknown",
    },
  },
});

test("selects a responsive candidate under the application base and caps oversized widths", () => {
  assert.deepEqual(sources("/workshop/brand/a", 65), {
    src: "/workshop/mid.webp",
    srcSet:
      "/workshop/small.webp 64w, /workshop/mid.webp 128w, /workshop/large.webp 256w",
    sizes: "65px",
  });
  assert.equal(sources("/brand/a", 256).src, "/workshop/large.webp");
  assert.equal(sources("/brand/a", 900).src, "/workshop/large.webp");
  assert.equal(sources("/brand/a", Number.NaN).sizes, "64px");
});

test("invalid or absent candidates fall back to the original program resource", () => {
  for (const path of [
    "/brand/b",
    "/providers/icon.svg",
    "/presentation-templates/other.png",
  ]) {
    assert.deepEqual(sources(path), { src: programAsset(path) });
  }
  assert.deepEqual(sources("/workshop/brand/unlisted.png"), {
    src: "/workshop/brand/unlisted.png",
  });
});

test("external, data, blob, unrelated and unsupported API sources remain opaque", () => {
  for (const source of [
    "https://example.invalid/v1/files/1/content",
    "//cdn.invalid/brand/a",
    "blob:local",
    "data:image/png;base64,AA==",
    "/v1/private/content",
    "/v1/files/id/content/more",
    "/not-brand/a",
    "constructor",
  ]) {
    assert.deepEqual(sources(source), { src: source });
    assert.equal(imagePreviewSource(source), source);
  }
});

test("workshop manifest remains optional and is mapped by each selecting host", () => {
  const selected = createPublicImageSources({
    base: "/workshop/",
    programAsset,
    variants: imageVariants,
  });
  const key = "/brand/audio-annotation-mark.png";
  assert.equal(selected(key, 64).src, programAsset(imageVariants[key]["64"]));
  assert.deepEqual(selected("/presentation-templates/html-template.png", 641), {
    src: programAsset("/presentation-templates/html-template.png"),
  });
  assert.equal(sources(key, 64).src, programAsset(key));
});

test("the optional local-brand catalog contains only current delivered workshop marks", () => {
  const marks = [
    "audio-annotation-mark", "brand-mark-white", "brand-mark",
    "galgame-workshop-mark-cutout", "galgame-workshop-mark",
    "presentation-workshop-mark", "thought-workshop-mark", "video-editor-mark",
    "visual-workshop-mark-cutout", "visual-workshop-mark",
  ];
  assert.deepEqual(Object.keys(imageVariants).sort(), marks.map((name) => `/brand/${name}.png`).sort());
  for (const variants of Object.values(imageVariants)) {
    assert.deepEqual(Object.keys(variants).sort(), ["128", "256", "64"]);
    for (const path of Object.values(variants)) assert.match(path, /^\/brand\/thumbnails\/[^/]+\.webp$/);
  }
  for (const key of ["/brand/agent-workbench-mark.png", "/brand/director-desk-mark.png", "/brand/favicon.png",
    "/brand/interview-assistant-mark.png", "/brand/motion-compositor-mark.png", "/brand/spreadsheet-workshop-mark.png",
    ...["html-template", "report-background", "structured-template", "visual-generation"].map((name) => `/presentation-templates/${name}.png`)]) {
    assert.deepEqual(createPublicImageSources({base:"/workshop/", programAsset, variants:imageVariants})(key), {src:programAsset(key)});
  }
});

test("thumbnail mapping changes only approved paths and preserves query values and fragments", () => {
  for (const verb of ["content", "download", "thumbnail"]) {
    const path =
      "/v1/files/item/" + verb + "?size=1&version=x?y&size=2#fragment";
    assert.equal(
      imagePreviewSource(path, 320),
      "/v1/files/item/thumbnail?size=320&version=x%3Fy#fragment",
    );
  }
  for (const path of [
    "/v1/account/profile/avatar",
    "/v1/model-test/generation-tasks/id/content",
    "/v1/model-test/conversations/id/attachments/ref/content",
    "/v1/thought-workshop/community/publications/id/cover",
    "/v1/thought-workshop/community/publications/id/assets/ref/content",
    "/v1/creative-workshop/items/id/cover",
    "/v1/creative-workshop/releases/id/cover",
  ])
    assert.equal(imagePreviewSource(path), path + "?size=640");
});

test("server rendering uses explicit sizes without requiring a DOM or exposing a private path", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "responsive-image-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const outfile = join(dir, "ssr.cjs");
  await build({
    stdin: {
      resolveDir: fileURLToPath(new URL("../web/", import.meta.url)),
      loader: "tsx",
      contents: `
        import {renderToStaticMarkup} from "react-dom/server";
        import {createResponsiveImage,createImagePreview} from "@fpl/responsive-image";
        const ResponsiveImage = createResponsiveImage({
          base:"/app/",programAsset:path=>"/app"+path,
          variants:{"/brand/mark":{64:"/small.svg",128:"/large.svg"}},
        });
        const ImagePreview = createImagePreview({
          ResponsiveImage,LoadingState:()=>null,
          useApiBlobUrl(path){
            if(path) throw Error("unexpected read during SSR");
            return {url:"",error:null}
          },
        });
        export const markup=renderToStaticMarkup(<>
          <ResponsiveImage src="/brand/mark" width={80} alt="brand"/>
          <ImagePreview src="/v1/files/private/content"/>
        </>);
      `,
    },
    bundle: true,
    platform: "node",
    format: "cjs",
    jsx: "automatic",
    outfile,
  });
  const { markup } = (await import(pathToFileURL(outfile).href)).default;
  assert.match(markup, /sizes="80px"/);
  assert.match(markup, /src="\/app\/large.svg"/);
  assert.match(markup, /loading="lazy"/);
  assert.doesNotMatch(markup, /private/);
});
