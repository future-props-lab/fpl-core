import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { build } from "esbuild";

async function load(entry) {
  const result = await build({
    entryPoints: [
      resolve(
        import.meta.dirname,
        "../packages/js/design/assistant-runtime",
        entry,
      ),
    ],
    bundle: true,
    format: "esm",
    platform: "browser",
    metafile: true,
    write: false,
    define: {
      "process.env.NODE_ENV": '"production"',
      "location.pathname": '"/projects/a"',
    },
  });
  const inputs = Object.keys(result.metafile.inputs);
  const exported = await import(
    "data:text/javascript;base64," +
      Buffer.from(result.outputFiles[0].text).toString("base64")
  );
  return { inputs, ...exported };
}

test("history groups by both resource and project, preserving recency, search and pending edits", async () => {
  const { inputs, groupConversations } = await load("conversationGroups.ts");
  assert.equal(inputs.length, 1);
  const apps = [{ id: "deck", name: "演示", brandImage: "deck.svg" }];
  const catalog = [{ resource: "presentation", app: "deck" }];
  const deck = { id: "a", resource: "presentation", title: "Demo" };
  const video = { id: "a", resource: "video", title: "视频" };
  const conversations = [[deck], [video], [], [deck, video], [deck]].map(
    (projects, i) => ({
      id: String(i),
      projects,
      title: "会话" + i,
      updated_at: "2026-01-0" + (i + 1),
    }),
  );
  const ids = (search, editingId) =>
    groupConversations(catalog, apps, conversations, search, editingId).map(
      (g) => [g.name, g.workshop?.id, g.items.map((i) => i.id)],
    );
  assert.deepEqual(ids(""), [
    ["Demo", "deck", ["4", "0"]],
    ["跨项目", undefined, ["3"]],
    ["未关联项目", undefined, ["2"]],
    ["视频", undefined, ["1"]],
  ]);
  assert.deepEqual(ids("  dEmO  ", "2"), ids("").slice(0, 3));
  assert.deepEqual(ids("会话1"), [["视频", undefined, ["1"]]]);
  assert.deepEqual(
    conversations.map((c) => c.id),
    ["0", "1", "2", "3", "4"],
  );
});

test("editor references include only selected elements and bounded values, with explicit unsaved state", async () => {
  const { inputs, assistantElementSource, elementReference } =
    await load("elements.ts");
  assert.ok(
    inputs.every(
      (input) => input.endsWith("/elements.ts") || input.includes("/react/"),
    ),
    inputs.join(","),
  );
  const slide = { id: "s", kind: "slide", name: "标题" };
  const item = {
    id: "n",
    kind: "slide_element",
    parentId: "s",
    name: "a".repeat(201),
    value: "b".repeat(2001),
    unsaved: false,
  };
  const source = assistantElementSource(
    {
      resource: "presentation",
      projectId: "a",
      application: "演示",
      unsaved: true,
    },
    [slide, item],
    ["n", "missing", "s"],
  );
  assert.deepEqual(source.selected(), [item, slide]);
  assert.equal(source.resolve("n", "slide"), undefined);
  assert.equal(source.resolve("n", "slide_element", "other"), undefined);
  assert.equal(source.resolve("n", "slide_element", "s"), item);
  assert.deepEqual(elementReference(source, item), {
    id: "n",
    application: "演示",
    name: "a".repeat(200),
    value: "b".repeat(2000),
    source: "/projects/a",
    target: {
      project_resource: "presentation",
      project_id: "a",
      element_kind: "slide_element",
      element_id: "n",
      parent_id: "s",
      unsaved: false,
    },
  });
  assert.equal(elementReference(source, slide).target.unsaved, true);
});
