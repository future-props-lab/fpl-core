import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { build } from "esbuild";

test("recent cards stay visible on refresh and only successful empty lists show guidance", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "workshop-home-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const outfile = join(dir, "recent.cjs");
  await build({
    stdin: {
      resolveDir: fileURLToPath(new URL("../web/", import.meta.url)),
      loader: "tsx",
      contents: `
        import { renderToStaticMarkup } from "react-dom/server";
        import { WorkshopHomeRecent } from "./src/features/home/WorkshopHomeRecent";
        export function render(status, ids = []) {
          return renderToStaticMarkup(
            <WorkshopHomeRecent label="文稿" href="/documents" status={status}
              onRetry={() => { throw Error("unexpected retry"); }}
              emptyTitle="尚无文稿" emptyDescription="新建或导入">
              {ids.map(id => <article key={id}>{id}</article>)}
            </WorkshopHomeRecent>
          );
        }
      `,
    },
    bundle: true,
    platform: "node",
    format: "cjs",
    jsx: "automatic",
    outfile,
  });
  const { render } = (await import(pathToFileURL(outfile).href)).default;
  const loading = render("pending");
  assert.match(loading, /aria-busy="true"/);
  assert.equal(loading.match(/workshop-home-frame__skeleton/g)?.length, 3);
  assert.doesNotMatch(loading, /尚无文稿|重新加载/);
  const failed = render("error");
  assert.match(failed, /role="alert".*暂时无法读取最近文稿.*重新加载/);
  assert.doesNotMatch(failed, /尚无文稿|skeleton/);
  const empty = render("success");
  assert.match(empty, /最近文稿.*href="\/documents".*全部文稿/);
  assert.match(empty, /尚无文稿.*新建或导入/);
  for (const status of ["pending", "success", "error"]) {
    const retained = render(status, ["z", "a"]);
    assert.match(retained, /<article>z<\/article><article>a<\/article>/);
    assert.equal(retained.includes("重新加载"), status === "error");
    assert.doesNotMatch(retained, /尚无文稿|skeleton/);
  }
});
