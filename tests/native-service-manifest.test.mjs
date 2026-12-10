import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, writeFile, stat, rm } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { pathToFileURL } from "node:url";
import { createHash } from "node:crypto";
import { zipSync, strToU8 } from "fflate";
import { nativeServiceManifestSchema } from "../src/native-service-manifest.ts";
import { unpackService } from "../lib/runtime-files.js";
const sha = (value) => createHash("sha256").update(value).digest("hex");
function fixture() {
  const files = {
      "bin/fpl-presentation": strToU8("synthetic executable bytes"),
      "web/index.html": strToU8("<main>candidate</main>"),
    },
    bytes = zipSync(files);
  return {
    bytes,
    manifest: {
      protocol: 2,
      runtime: "go",
      id: "dsh-presentation-workshop",
      package: "@dsh-plugin-fpl/dsh-presentation-workshop",
      name: "Presentation",
      port: 9362,
      version: "fixture",
      platforms: ["darwin-arm64"],
      executable: "bin/fpl-presentation",
      web_root: "web",
      source_revisions: {
        "fpl-core": "2".repeat(40),
        "presentation-workshop": "3".repeat(40),
      },
      web_input_sha256: "4".repeat(64),
      engines: [],
      payload: "service.zip",
      sha256: sha(bytes),
      byte_size: bytes.length,
      expanded_size: Object.values(files).reduce((n, b) => n + b.length, 0),
      files: Object.fromEntries(
        Object.entries(files).map(([name, body]) => [name, sha(body)]),
      ),
    },
  };
}
test("native manifest binds service identity, public entry points and committed source inventory", () => {
  const { manifest } = fixture();
  assert(nativeServiceManifestSchema.safeParse(manifest).success);
  for (const patch of [
    { id: "dsh-video-editor" },
    { executable: "bin/another" },
    { web_root: "../escape" },
    { runtime: "python" },
    { protocol: 1 },
    { source_revisions: {} },
    {
      engines: [
        {
          kind: "video",
          directory: "engines/video",
          script: "engine.py",
          python: "3.13.15",
        },
      ],
    },
    { files: { ...manifest.files, "../escape": "a".repeat(64) } },
  ])
    assert(
      !nativeServiceManifestSchema.safeParse({ ...manifest, ...patch }).success,
      JSON.stringify(patch),
    );
});
test("verified unpack preserves executable-only modes and rejects changed bytes before publishing files", async (t) => {
  const root = await mkdtemp(join(tmpdir(), "fpl-native-payload-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const { manifest, bytes } = fixture(),
    source = join(root, "service.zip"),
    target = join(root, "program");
  await writeFile(source, bytes, { mode: 0o600 });
  const parsed = nativeServiceManifestSchema.parse(manifest);
  await unpackService(
    parsed,
    pathToFileURL(source),
    target,
    new AbortController().signal,
    [parsed.executable],
  );
  assert.equal(
    (await stat(join(target, parsed.executable))).mode & 0o777,
    0o700,
  );
  assert.equal(
    (await stat(join(target, "web/index.html"))).mode & 0o777,
    0o600,
  );
  await writeFile(source, Buffer.from(bytes).fill(1));
  await assert.rejects(
    unpackService(
      parsed,
      pathToFileURL(source),
      join(root, "damaged"),
      new AbortController().signal,
      [parsed.executable],
    ),
    (e) => e.code === "payload_digest",
  );
});

test("media and video export/asset declarations bind complete same-payload tools and scripts", () => {
  const { manifest: base } = fixture();
  const manifest = {
    ...base,
    id: "dsh-video-editor",
    package: "@dsh-plugin-fpl/dsh-video-editor",
    executable: "bin/fpl-video",
    source_revisions: {
      ...base.source_revisions,
      "video-editor": "5".repeat(40),
    },
    engines: [
      {
        kind: "video",
        directory: "engines/video",
        script: "engine.py",
        export_script: "export_engine.py",
        media_script: "media_engine.py",
        python: "3.13.15",
      },
    ],
    media: { directory: "media/bin", tools: ["ffmpeg", "ffprobe"] },
    files: Object.fromEntries(
      [
        "bin/fpl-video",
        "web/index.html",
        "engines/video/engine.py",
        "engines/video/export_engine.py",
        "engines/video/media_engine.py",
        "engines/video/uv.lock",
        "engines/video/pyproject.toml",
        "media/manifest.json",
        "media/bin/ffmpeg",
        "media/bin/ffprobe",
      ].map((name) => [name, "a".repeat(64)]),
    ),
  };
  assert(nativeServiceManifestSchema.safeParse(manifest).success);
  for (const patch of [
    { media: { directory: "/opt/homebrew/bin", tools: ["ffmpeg", "ffprobe"] } },
    { media: { directory: "media/bin", tools: ["ffmpeg"] } },
    { media: { directory: "media/bin", tools: ["ffmpeg", "curl"] } },
    {
      files: Object.fromEntries(
        Object.entries(manifest.files).filter(
          ([name]) => name !== "media/bin/ffprobe",
        ),
      ),
    },
    {
      files: Object.fromEntries(
        Object.entries(manifest.files).filter(
          ([name]) => name !== "media/manifest.json",
        ),
      ),
    },
    {
      files: Object.fromEntries(
        Object.entries(manifest.files).filter(
          ([name]) => name !== "engines/video/export_engine.py",
        "engines/video/media_engine.py",
        ),
      ),
    },
    { files: Object.fromEntries(Object.entries(manifest.files).filter(([name]) => name !== "engines/video/media_engine.py")) },
    { engines: [{...manifest.engines[0], media_script: "../outside.py"}] },
    { engines: [] },
  ])
    assert(
      !nativeServiceManifestSchema.safeParse({ ...manifest, ...patch }).success,
      JSON.stringify(patch),
    );
});

test("media unpack publishes only the declared provider and tools as executable, leaving every library and manifest private", async (t) => {
  const root = await mkdtemp(join(tmpdir(), "fpl-native-media-modes-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const { manifest: base } = fixture();
  const files = Object.fromEntries(
    [
      "bin/fpl-presentation",
      "web/index.html",
      "engines/agent/engine.py",
      "engines/agent/pyproject.toml",
      "engines/agent/uv.lock",
      "media/manifest.json",
      "media/bin/ffmpeg",
      "media/bin/ffprobe",
      "media/bin/libsynthetic.dylib",
    ].map((name) => [name, strToU8("synthetic exact payload " + name)]),
  );
  const bytes = zipSync(files);
  const manifest = nativeServiceManifestSchema.parse({
    ...base,
    id: "dsh-presentation-workshop",
    package: "@dsh-plugin-fpl/dsh-presentation-workshop",
    executable: "bin/fpl-presentation",
    engines: [
      {
        kind: "agent",
        directory: "engines/agent",
        script: "engine.py",
        python: "3.13.15",
      },
    ],
    media: { directory: "media/bin", tools: ["ffmpeg", "ffprobe"] },
    sha256: sha(bytes),
    byte_size: bytes.length,
    expanded_size: Object.values(files).reduce(
      (sum, file) => sum + file.length,
      0,
    ),
    files: Object.fromEntries(
      Object.entries(files).map(([name, body]) => [name, sha(body)]),
    ),
  });
  const archive = join(root, "service.zip"),
    target = join(root, "program");
  await writeFile(archive, bytes, { mode: 0o600 });
  const executables = [
    manifest.executable,
    ...manifest.media.tools.map(
      (name) => manifest.media.directory + "/" + name,
    ),
  ];
  await unpackService(
    manifest,
    pathToFileURL(archive),
    target,
    new AbortController().signal,
    executables,
  );
  for (const name of Object.keys(files)) {
    const mode = (await stat(join(target, name))).mode & 0o777;
    assert.equal(mode, executables.includes(name) ? 0o700 : 0o600, name);
  }
});
