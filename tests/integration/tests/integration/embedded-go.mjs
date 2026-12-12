/** Only the temporary Go providers paired by this acceptance run. */
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { readFile, realpath } from "node:fs/promises";
import { dirname, join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

async function catalog(core, expected) {
  const target = [...expected].sort();
  for (let attempt = 0; ; attempt++) {
    const state = await core.invoke({ method: "state", params: {} });
    assert(state.ok);
    assert.equal(state.value.mode, "embedded-applications");
    const ids = state.value.applications.map(({ id }) => id).sort();
    if (isDeepStrictEqual(ids, target)) return ids;
    assert(attempt < 100, "registered applications differ");
    await delay(30);
  }
}

function project(app, title, audio) {
  if (app === "visual-workshop") return { title, kind: "canvas" };
  if (app === "audio-annotation") return { title, asset_id: audio };
  if (app === "presentation-workshop") {
    return {
      title,
      document: {
        version: 4, width: 1280, height: 720,
        slides: [{ id: "slide-1", background: "#FFFFFF", notes: "", title, elements: [] }],
      },
    };
  }
  return { title };
}

async function decide(scope, handle, action, title, submit) {
  const session = handle.agent.session;
  let prompt;
  const unsubscribe = scope.on("session/event", (source, event) => {
    if (source.id === session.id && event.type === "fpl-visual/approval-start") prompt = event.data;
  });
  try {
    const pending = submit();
    const answer = async () => {
      for (let i = 0; !prompt; i++) {
        assert(i < 200, "missing visual approval");
        await delay(20);
      }
      const transport = scope.connection.createSharedFetchHandler("/api");
      const url = "http://127.0.0.1/api/fpl-visual-approvals?" +
        new URLSearchParams({ id: prompt.id, session: handle.agent.sessionId || session.id });
      const peer = scope.connection.browserPeer;
      const preview = await transport.fetch(new Request(url), peer);
      assert.equal(preview.status, 200);
      const { version, args } = await preview.json();
      assert.equal(args.body.title, title);
      const decision = await transport.fetch(new Request(url, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ action, version, args }),
      }), peer);
      assert.equal(decision.status, 200);
    };
    const [result] = await Promise.all([pending, answer()]);
    return result;
  } finally {
    unsubscribe();
  }
}

export async function openProviders(apps) {
  const manifest = process.env.FPL_HARNESS_GO;
  const directory = dirname(manifest);
  assert.equal(dirname(directory), dirname(process.env.FPL_HARNESS_WORK));
  assert.match(directory, /[/]six-dsh-[^/]+[/]go-pages-[^/]+$/);
  const { origins, audio } = JSON.parse(await readFile(manifest, "utf8"));
  assert.deepEqual(Object.keys(origins).sort(), [...apps].sort());
  assert.equal(new Set(Object.values(origins)).size, apps.length);
  for (const app of apps) {
    assert.match(origins[app], /^http:\/\/127\.0\.0\.1:\d+$/);
    const file = join(directory, app, "plugin.json");
    assert.equal(await realpath(file), file);
  }

  const calls = [], registrations = [];
  async function ready() {
    for (const app of apps) {
      const response = await fetch(origins[app] + "/ready", { redirect: "error", signal: AbortSignal.timeout(5000) });
      assert.equal(response.status, 200);
      await response.body.cancel();
    }
  }
  return {
    connection(app) {
      return { endpoint: origins[app], file: join(directory, app, "plugin.json") };
    },
    async verify(scope, handle, execute, fibers, tools) {
      registrations.push(await catalog(scope.dshCore, apps));
      for (const [app, { read, create }] of Object.entries(tools)) {
        const rows = async () => {
          const value = await execute(read);
          const entries = Array.isArray(value) ? value : value.items;
          assert(Array.isArray(entries));
          return entries;
        };
        assert.equal((await rows()).length, 0);
        const title = "DSH " + app;
        const visual = app === "visual-workshop";
        const submit = (reject = false) => execute(create, { body: project(app, title, audio) }, reject);
        if (visual) {
          await decide(scope, handle, "reject", title, () => submit(true));
          assert.equal((await rows()).length, 0, "rejected proposal created a project");
        }
        const created = visual ? await decide(scope, handle, "approve", title, submit) : await submit();
        assert.equal(created.title, title);
        assert(typeof created.id === "string" && created.id.length > 0);
        const after = await rows();
        assert.equal(after.length, 1);
        assert.equal(after[0].id, created.id);
        assert.equal(after[0].title, title);
        calls.push({
          app, path: read.path, createdAndListed: true, rejectedThenApproved: visual,
          projectDigest: createHash("sha256").update(created.id).digest("hex"),
        });
      }
      await fibers.shift().dispose();
      registrations.push(await catalog(scope.dshCore, apps.slice(1)));
      await ready();
    },
    async report(scope) {
      registrations.push(await catalog(scope.dshCore, []));
      await ready();
      return {
        passed: true, providers: "isolated Go", standaloneCoreRegistered: false,
        registrations, calls, readyAfterDetach: apps,
      };
    },
  };
}
