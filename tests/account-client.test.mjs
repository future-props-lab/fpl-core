import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test from "node:test";
import { createAccountApi } from "../packages/js/sdk/account-client/index.ts";

const require = createRequire(
  new URL("../packages/js/sdk/account-client/package.json", import.meta.url),
);
const { default: createClient } = require("openapi-fetch");

function host(name, respond = () => Response.json({ name })) {
  const calls = [];
  const uploads = [];
  const api = createClient({
    baseUrl: "https://" + name + ".invalid",
    credentials: "include",
    fetch: async (request) => {
      calls.push(request);
      return respond(request);
    },
  });
  api.use({
    onRequest({ request }) {
      if (request.method !== "GET") request.headers.set("X-CSRF-Token", name);
    },
  });
  const commands = createAccountApi({
    api,
    unwrap: async ({ data, response, error }) => {
      if (!response.ok) throw error;
      return data;
    },
    createUploadTransfer(progress) {
      let form;
      return {
        capture(value) {
          form = value;
          return value;
        },
        async fetch(request) {
          uploads.push({ request, form, progress });
          return respond(request);
        },
      };
    },
  });
  return { calls, uploads, commands };
}

test("session probes return the raw response; unwrap and host binding stay local", async () => {
  const a = host("a", () =>
    Response.json({ code: "expired" }, { status: 401 }),
  );
  const b = host("b");
  const raw = await a.commands.requestCurrentSession();
  assert.equal(raw.response.status, 401);
  assert.deepEqual(raw.error, { code: "expired" });
  await assert.rejects(a.commands.getMe(), { code: "expired" });
  assert.deepEqual(await b.commands.getMe(), { name: "b" });
  assert.equal(a.calls.length, 2);
  assert.equal(b.calls.length, 1);
  assert.equal(b.calls[0].url, "https://b.invalid/v1/auth/me");
  assert.equal(b.calls[0].headers.has("X-CSRF-Token"), false);
});

test("commands retain methods, path keys, revision checks, scopes and host middleware", async () => {
  const { commands: c, calls } = host("app");
  const key = { id: "key", revision: 13 };
  const user = { id: "person", revision: 21 };
  const cases = [
    [
      () => c.login("u", "test"),
      "POST",
      "auth/login",
      { username: "u", password: "test" },
    ],
    [() => c.logout(), "POST", "auth/logout"],
    [
      () => c.changePassword("before", "after"),
      "POST",
      "auth/change-password",
      { current_password: "before", new_password: "after" },
    ],
    [
      () => c.updateProfile("d", null, 3),
      "PATCH",
      "account/profile",
      { display_name: "d", email: null, expected_revision: 3 },
    ],
    [
      () => c.deleteAvatar(4),
      "DELETE",
      "account/profile/avatar",
      { expected_revision: 4 },
    ],
    [() => c.listAccountSessions(), "GET", "account/sessions"],
    [() => c.deleteAccountSession("s"), "DELETE", "account/sessions/s"],
    [() => c.revokeOtherSessions(), "POST", "account/sessions/revoke-others"],
    [() => c.listApiKeys(), "GET", "account/api-keys"],
    [
      () => c.createApiKey("n", ["studio:read"], 14),
      "POST",
      "account/api-keys",
      { name: "n", scopes: ["studio:read"], expires_in_days: 14 },
    ],
    [
      () => c.revokeApiKey(key),
      "POST",
      "account/api-keys/key/revoke",
      { expected_revision: 13 },
    ],
    [
      () => c.renewApiKey(key, 30),
      "POST",
      "account/api-keys/key/renew",
      { expected_revision: 13, expires_in_days: 30 },
    ],
    [
      () => c.deleteApiKey(key),
      "DELETE",
      "account/api-keys/key",
      { expected_revision: 13 },
    ],
    [() => c.listSecurityEvents(), "GET", "account/security-events"],
    [() => c.listPlatformAccounts(), "GET", "platform/accounts"],
    [
      () => c.createPlatformAccount("u", "d"),
      "POST",
      "platform/accounts",
      { username: "u", display_name: "d", is_platform_admin: false },
    ],
    [
      () => c.updatePlatformAccount(user, "disabled"),
      "PATCH",
      "platform/accounts/person",
      { status: "disabled", expected_revision: 21 },
    ],
    [
      () => c.resetPlatformAccountPassword(user),
      "POST",
      "platform/accounts/person/reset-password",
      { expected_revision: 21 },
    ],
  ];
  for (const [run, method, path, body] of cases) {
    await run();
    assert.equal(calls.length, 1, path);
    const request = calls.shift();
    assert.equal(request.method, method);
    assert.equal(request.url, "https://app.invalid/v1/" + path);
    assert.equal(request.credentials, "include");
    assert.equal(
      request.headers.get("X-CSRF-Token"),
      method === "GET" ? null : "app",
    );
    assert.deepEqual(request.body ? await request.json() : undefined, body);
  }
});

test("reauthentication and secret reveal propagate caller cancellation without replay", async () => {
  const { commands, calls } = host("abort", (request) => {
    request.signal.throwIfAborted();
    assert.fail("aborted signal was lost");
  });
  const signal = AbortSignal.abort();
  await assert.rejects(commands.reauthenticate("test", signal), {
    name: "AbortError",
  });
  await assert.rejects(commands.revealApiKeySecret("key", signal), {
    name: "AbortError",
  });
  assert.deepEqual(
    calls.map((r) => new URL(r.url).pathname),
    ["/v1/auth/reauth", "/v1/account/api-keys/key/secret"],
  );
  assert.deepEqual(await calls[0].json(), { password: "test" });
  assert.equal(calls[1].body, null);
});

test("concurrent avatars retain each original file, revision, progress callback and authenticated fetch", async () => {
  const { commands, calls, uploads } = host("avatar");
  const inputs = [1, 2].map((id) => ({
    file: new File([String(id)], id + ".png"),
    id,
    onProgress: () => id,
  }));
  await Promise.all(
    inputs.map(({ file, id, onProgress }) =>
      commands.putAvatar(file, id, { onProgress }),
    ),
  );
  assert.equal(calls.length, 0);
  assert.equal(uploads.length, 2);
  for (const { form, request, progress } of uploads) {
    const { file, id, onProgress } =
      inputs[Number(form.get("expected_revision")) - 1];
    assert.equal(form.get("file"), file);
    assert.equal(progress, onProgress);
    assert.equal(request.method, "PUT");
    assert.equal(
      request.url,
      "https://avatar.invalid/v1/account/profile/avatar",
    );
    assert.equal(request.credentials, "include");
    assert.equal(request.headers.get("X-CSRF-Token"), "avatar");
    assert.match(
      request.headers.get("content-type"),
      /^multipart\/form-data; boundary=/,
    );
    const sent = await request.formData();
    assert.equal(await sent.get("file").text(), String(id));
    assert.equal(sent.get("expected_revision"), String(id));
  }
});
