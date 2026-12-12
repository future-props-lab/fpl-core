import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate as nextTurn } from "node:timers/promises";
import { createFileBrowserAdapter } from "../packages/js/design/file-picker/src/fileBrowserAdapter.ts";

const json = (data) => Response.json(data);
const projects = "/v1/app/file-projects";

test("scoped adapters use the host project directory and preserve explicit providers", async () => {
  const { signal } = new AbortController();
  const options = {
    id: "host",
    projectFiles: "references",
    request: async (path, init) => {
      assert.equal(path, projects);
      assert.equal(init.signal, signal);
      return json({
        items: [
          { id: "a", title: "A", name: "old" },
          { id: "b", name: "B" },
          { id: "c" },
        ],
      });
    },
  };
  const scope = { accountId: "owner", serviceOrigin: "http://localhost" };
  assert.deepEqual(
    await createFileBrowserAdapter(options).forScope(scope).projects(signal),
    [
      { id: "a", title: "A" },
      { id: "b", title: "B" },
      { id: "c", title: "c" },
    ],
  );
  const custom = createFileBrowserAdapter({
    ...options,
    projects: async () => [{ id: "special", title: "Custom" }],
  });
  assert.equal((await custom.forScope(scope).projects())[0].id, "special");
});

test("project references use only scoped IDs and bounded, ordered, read-only metadata", async () => {
  const { signal } = new AbortController();
  const ids = ["cover", "a b", "one", "two", "three", "four", "cover"];
  let active = 0,
    peak = 0,
    closed = 0;
  const reads = [];
  const adapter = createFileBrowserAdapter({
    id: "fixture",
    projectFiles: "references",
    async request(path, init) {
      assert.equal(init.signal, signal);
      if (path === projects + "/p%20q/references")
        return json({ asset_ids: ids });
      assert.equal(init.headers.Range, "bytes=0-0");
      reads.push(path);
      active++;
      peak = Math.max(active, peak);
      if (path === "/v1/files/cover/content") await nextTurn();
      else await Promise.resolve();
      active--;
      return new Response(
        new ReadableStream({
          cancel() {
            closed++;
          },
        }),
        {
          headers: { "content-range": "bytes 0-0/500" },
          status: 206,
        },
      );
    },
  });
  const page = await adapter.browse({ projectId: "p q" }, signal);
  assert.deepEqual(
    reads,
    [...new Set(ids)].map(
      (id) => "/v1/files/" + encodeURIComponent(id) + "/content",
    ),
  );
  assert.equal(peak, 4);
  assert.equal(closed, 6);
  assert.deepEqual(
    page.items.map((item) => item.id),
    [...new Set(ids)],
  );
  assert(
    page.items.every(
      (item) =>
        item.size === 500 &&
        !item.canRemove &&
        !item.canMove &&
        !item.canRename,
    ),
  );
  await assert.rejects(adapter.remove(page.items[0]), /项目内解除/);
});

for (const outcome of ["revoked", "aborted"]) {
  test(`a late ${outcome} metadata read releases the stream and does not drain the remaining queue`, async () => {
    const controller = new AbortController();
    let closed = 0,
      reads = 0;
    const adapter = createFileBrowserAdapter({
      id: "fixture",
      projectFiles: "references",
      async request(path) {
        if (path.endsWith("/references"))
          return json({
            asset_ids: Array.from({ length: 20 }, (_, i) => String(i)),
          });
        reads++;
        const first = path.endsWith("/0/content");
        if (first && outcome === "aborted") controller.abort();
        if (!first) await nextTurn();
        return new Response(
          new ReadableStream({
            cancel() {
              closed++;
            },
          }),
          {
            status: first && outcome === "revoked" ? 403 : 206,
          },
        );
      },
    });
    await assert.rejects(
      adapter.browse({ projectId: "p" }, controller.signal),
      outcome === "revoked" ? /403/ : { name: "AbortError" },
    );
    await nextTurn();
    assert(reads <= 4);
    assert.equal(closed, reads);
  });
}

test("missing references and cancelled directory reads cannot appear as empty projects", async () => {
  const controller = new AbortController();
  let calls = 0;
  const adapter = createFileBrowserAdapter({
    id: "fixture",
    projectFiles: "references",
    request: async () => {
      calls++;
      return json({ asset_ids: ["real", null] });
    },
  });
  await assert.rejects(adapter.browse({ projectId: "p" }), /引用/);
  controller.abort();
  await assert.rejects(adapter.projects(controller.signal), {
    name: "AbortError",
  });
  await assert.rejects(adapter.browse({ projectId: "p" }, controller.signal), {
    name: "AbortError",
  });
  assert.equal(calls, 1);
});

test("native project ports keep the host's upload fields, revisions and bodyless deletes", async () => {
  const { signal } = new AbortController();
  const calls = [];
  const adapter = createFileBrowserAdapter({
    id: "fixture",
    request: async (path, init) => {
      calls.push([path, init]);
      if (path === "/projects/p") return json({ items: [], breadcrumbs: [] });
      return new Response(null, { status: 204 });
    },
    projectFiles: ({ read, write, upload }) => ({
      browse: (id, signal) => read("/projects/" + id, signal),
      upload: (id, file, signal) =>
        upload("/files", file, signal, { project_id: id }),
      rename: (item, title) =>
        write("/files/" + item.id, "PATCH", { title, revision: item.revision }),
      remove: (item) =>
        write("/files/" + item.id + "?rev=" + item.revision, "DELETE"),
    }),
  });
  const location = { projectId: "p" };
  await adapter.browse(location, signal);
  const file = new File(["demo"], "a.txt");
  await adapter.upload([file], location, signal, () => {});
  const item = { id: "a", source: "project", projectId: "p", revision: 7 };
  await adapter.rename(item, "renamed");
  await adapter.remove(item);
  assert.deepEqual(
    calls.map(([path]) => path),
    ["/projects/p", "/files", "/files/a", "/files/a?rev=7"],
  );
  assert.equal(calls[0][1].signal, signal);
  const upload = calls[1][1];
  assert.equal(upload.method, "POST");
  assert.equal(upload.signal, signal);
  assert.equal(upload.headers, undefined);
  assert.equal(upload.body.get("upload"), file);
  assert.equal(upload.body.get("project_id"), "p");
  assert.equal(calls[2][1].method, "PATCH");
  assert.equal(calls[2][1].headers["Content-Type"], "application/json");
  assert.deepEqual(JSON.parse(calls[2][1].body), {
    title: "renamed",
    revision: 7,
  });
  assert.equal(calls[3][1].method, "DELETE");
  assert.equal(calls[3][1].body, undefined);
  assert.equal(calls[3][1].headers, undefined);
});
