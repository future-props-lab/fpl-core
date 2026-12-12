import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readdir, writeFile, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { coreRequire } from "../scripts/browser-dependencies.mjs";
import { redactBrowserTrace, saveBrowserTrace } from "../scripts/browser-trace.mjs";
const { zipSync, unzipSync } = coreRequire("fflate");
test("trace evidence preserves flow and binary screenshots while stripping authentication material", async () => {
  const root = await mkdtemp(join(tmpdir(), "fpl-trace-"));
  try {
    const path = join(root, "trace.zip"),
      token = "synthetic-session-secret",
      password = "synthetic-password",
      code = "synthetic-once-code";
    const network = {
      request: {
        url: "http://127.0.0.1/v1/auth/login",
        headers: [
          {
            name: "Cookie",
            value:
              "core_session=" +
              token +
              "; core_csrf=synthetic-csrf-secret; legacy_auth=legacy-cookie-secret",
          },
          { name: "X-API-Key", value: "header-api-key-secret" },
        ],
        postData: { text: JSON.stringify({ password }) },
      },
      response: {
        status: 200,
        cookies: [{ name: "legacy-auth", value: "standalone-cookie-secret" }],
        content: { _sha1: "body" },
      },
    };
    const data = {
      "trace.network": JSON.stringify(network) + "\n",
      "trace.trace":
        JSON.stringify({
          params: {
            value: password,
            url: "http://127.0.0.1/apps/auth/callback#code=" + code,
          },
        }) + "\n",
      "resources/body": JSON.stringify({
        token,
        api_key: "body-api-key-secret",
        owner: { id: "keep-account-id" },
      }),
      "image.png": new Uint8Array([137, 80, 78, 71, 255]),
    };
    await writeFile(
      path,
      zipSync(
        Object.fromEntries(
          Object.entries(data).map(([k, v]) => [
            k,
            typeof v === "string" ? new TextEncoder().encode(v) : v,
          ]),
        ),
      ),
    );
    await redactBrowserTrace(path);
    const clean = unzipSync(await readFile(path));
    for (const name of ["trace.network", "trace.trace", "resources/body"]) {
      const text = new TextDecoder().decode(clean[name]);
      for (const secret of [
        token,
        password,
        code,
        "synthetic-csrf-secret",
        "legacy-cookie-secret",
        "header-api-key-secret",
        "standalone-cookie-secret",
        "body-api-key-secret",
      ])
        assert.ok(!text.includes(secret));
      JSON.parse(text);
    }
    assert.equal(
      JSON.parse(new TextDecoder().decode(clean["resources/body"])).owner.id,
      "keep-account-id",
    );
    assert.deepEqual(clean["image.png"], data["image.png"]);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("trace publication redacts explicit fixture cookies and removes failed attempts", async () => {
  const output = await mkdtemp(join(tmpdir(), "private trace "));
  const target = join(output, "trace.zip");
  const secret = "cookie+without-header/123";
  const publish = (stop) => saveBrowserTrace({ tracing: { stop } }, output, [secret]);
  try {
    await publish(({ path }) => writeFile(path, zipSync({
      "trace.trace": new TextEncoder().encode(JSON.stringify([secret, encodeURIComponent(secret)])),
    })));
    const trace = unzipSync(await readFile(target));
    assert.deepEqual(JSON.parse(new TextDecoder().decode(trace["trace.trace"])), ["[redacted]", "[redacted]"]);
    assert.deepEqual(await readdir(output), ["trace.zip"]);
    await assert.rejects(publish(({ path }) => writeFile(path, secret)), /zip/i);
    assert.deepEqual(await readdir(output), []);
    await assert.rejects(publish(async ({ path }) => {
      await writeFile(path, secret);
      throw Error("browser stopped mid-trace");
    }), /browser stopped/);
    assert.deepEqual(await readdir(output), []);
  } finally {
    await rm(output, { recursive: true, force: true });
  }
});
