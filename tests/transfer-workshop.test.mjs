import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test from "node:test";
import * as errors from "../packages/js/sdk/http-errors/index.js";
import {
  createWorkshopClient,
  filenameFromContentDisposition,
} from "../packages/js/sdk/transfer/workshop.ts";

const require = createRequire(new URL("../web/package.json", import.meta.url));
const { default: createClient } = require("openapi-fetch");

function setup(t, respond) {
  const calls = [],
    notices = [],
    revisions = [];
  t.mock.method(globalThis, "fetch", respond);
  const client = createWorkshopClient({
    baseUrl: "https://workshop.invalid/api/",
    send(request, dispatch) {
      assert.equal(request.credentials, "include");
      assert.equal(request.headers.get("x-build"), "fixture");
      calls.push(request);
      return dispatch(request);
    },
    applySessionHeaders(request) {
      request.headers.set("x-session", "active");
      return request;
    },
    addApplicationBuild(request) {
      assert.equal(request.headers.get("x-session"), "active");
      request.headers.set("x-build", "fixture");
      return request;
    },
    observeApplicationBuild: (response) => revisions.push(response.status),
    notifyAuthRequired: () => notices.push("login"),
    notifyPermissionsChanged: () => notices.push("permissions"),
    errors,
  });
  const api = createClient(client.options);
  api.use(client.middleware);
  return { ...client, api, calls, notices, revisions };
}

test("OpenAPI preserves the original error body and only exempts the reauth challenge", async (t) => {
  const { api, unwrap, notices, revisions, calls } = setup(t, (request) =>
    Response.json(
      {
        code: request.headers.get("reason"),
        detail: "fixture",
      },
      { status: 401 },
    ),
  );
  const post = async (path, reason) => {
    const result = await api.POST(path, { headers: { reason } });
    assert.equal(result.error.code, reason);
    await assert.rejects(
      unwrap(result),
      (e) =>
        e instanceof errors.ApiError &&
        e.status === 401 &&
        e.problem.code === reason,
    );
  };
  await post("/v1/auth/reauth", "invalid_credentials");
  assert.deepEqual(notices, []);
  await post("/v1/auth/reauth", "expired");
  await post("/v1/files", "invalid_credentials");
  assert.deepEqual(notices, ["login", "login"]);
  assert.deepEqual(revisions, [401, 401, 401]);
  assert.equal(calls.length, 3);
});

test("both transports report only the two permission codes and share host ApiError", async (t) => {
  const { api, unwrap, requestApi, notices, revisions } = setup(t, (request) =>
    Response.json({ code: request.headers.get("reason") }, { status: 403 }),
  );
  for (const reason of [
    "insufficient_permission",
    "insufficient_scope",
    "other",
  ]) {
    const init = { headers: { reason } };
    const matches = (e) =>
      e instanceof errors.ApiError &&
      e.status === 403 &&
      e.problem.code === reason;
    await assert.rejects(requestApi("files", init), matches);
    await assert.rejects(unwrap(await api.GET("/files", init)), matches);
    assert.equal(notices.length, reason === "insufficient_permission" ? 2 : 4);
  }
  assert.deepEqual(notices, Array(4).fill("permissions"));
  assert.deepEqual(revisions, Array(6).fill(403));
});

test("raw 401 always notifies, malformed responses still throw the host error", async (t) => {
  const { requestApi, notices } = setup(t, (request) =>
    request.url.endsWith("/reauth")
      ? Response.json({ code: "invalid_credentials" }, { status: 401 })
      : new Response("not JSON", { status: 401 }),
  );
  for (const path of ["/v1/auth/reauth", "files"]) {
    await assert.rejects(
      requestApi(path),
      (e) => e instanceof errors.ApiError && e.status === 401,
    );
  }
  assert.deepEqual(notices, ["login", "login"]);
});

test("raw download keeps progress, API base and sanitized filenames, cancellation never retries", async (t) => {
  const controller = new AbortController();
  const { fetchApiDownload, fetchApiBlob, calls, revisions } = setup(
    t,
    async (request, init) => {
      if (request.url.endsWith("cancel")) {
        assert.equal(init.signal, controller.signal);
        init.signal.throwIfAborted();
      }
      return new Response("abc", {
        headers: {
          "content-length": "3",
          "content-disposition":
            "attachment; filename*=UTF-8''%E5%9B%BE%2F1.png",
        },
      });
    },
  );
  const events = [];
  const result = await fetchApiDownload("file", {
    onProgress: (p) => events.push(p),
  });
  assert.equal(await result.blob.text(), "abc");
  assert.equal(result.filename, "图_1.png");
  assert.equal(calls[0].url, "https://workshop.invalid/api/file");
  assert.equal(events.at(-1).phase, "completed");
  assert.equal(events.at(-1).loaded, 3);
  assert.equal(
    filenameFromContentDisposition("filename*=UTF-8''%zz; filename=\"a\\b\""),
    "a_b",
  );
  assert.equal(filenameFromContentDisposition(null), null);
  controller.abort();
  await assert.rejects(fetchApiBlob("/cancel", { signal: controller.signal }), {
    name: "AbortError",
  });
  assert.deepEqual(revisions, [200]);
  assert.equal(calls.length, 2);
});

test("OpenAPI per-call fetch still enters the editor once and unwraps 204", async (t) => {
  const { api, unwrap, transferFetch, createUploadTransfer, calls, revisions } =
    setup(t, async (request) => {
      if (request.method === "POST") {
        assert.equal((await request.formData()).get("sample"), "hello");
        return new Response(null, { status: 204 });
      }
      return Response.json({ value: 0 });
    });
  const upload = createUploadTransfer();
  const result = await api.POST("/upload", {
    body: { sample: "hello" },
    bodySerializer: ({ sample }) => {
      const body = new FormData();
      body.append("sample", sample);
      return upload.capture(body);
    },
    fetch: upload.fetch,
  });
  assert.equal(await unwrap(result), undefined);
  const events = [];
  const response = await api.GET("/sample", {
    fetch: transferFetch((p) => events.push(p)),
  });
  assert.deepEqual(await unwrap(response), { value: 0 });
  assert.equal(events.at(-1).phase, "completed");
  assert.equal(calls.length, 2);
  assert.deepEqual(revisions, [204, 200]);
});
