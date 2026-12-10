/** Versioned native payload declaration; business state is never part of this archive. */
import { z } from "zod";
const relative = z
  .string()
  .min(1)
  .max(200)
  .refine(
    (path) =>
      !path.startsWith("/") &&
      !path.includes("\\") &&
      path
        .split("/")
        .every((part) => part !== "" && part !== "." && part !== ".."),
    "relative payload path",
  );
export const nativeServiceManifestSchema = z
  .object({
    protocol: z.literal(2),
    runtime: z.literal("go"),
    id: z.enum([
      "dsh-visual-workshop",
      "dsh-video-editor",
      "dsh-presentation-workshop",
      "dsh-thought-workshop",
      "dsh-galgame-workshop",
      "dsh-audio-annotation",
    ]),
    name: z.string().min(1).max(120),
    port: z.number().int().min(1024).max(65535),
    version: z.string().min(1),
    package: z.string().regex(/^@dsh-plugin-fpl\/dsh-[a-z0-9-]+$/),
    platforms: z.array(z.enum(["darwin-arm64", "darwin-x64"])).min(1),
    executable: relative,
    web_root: z.literal("web"),
    web_input_sha256: z.string().regex(/^[a-f0-9]{64}$/),
    source_revisions: z.record(z.string(), z.string().regex(/^[a-f0-9]{40}$/)),
    engines: z
      .array(
        z
          .object({
            kind: z.enum(["video", "agent", "presentation", "media", "galgame"]),
            directory: relative,
            script: relative,
            export_script: z.literal("export_engine.py").optional(),
            media_script: z.literal("media_engine.py").optional(),
            python: z.literal("3.13.15"),
          })
          .strict(),
      )
      .max(4),
    media: z
      .object({
        directory: z.literal("media/bin"),
        tools: z.tuple([z.literal("ffmpeg"), z.literal("ffprobe")]),
      })
      .strict()
      .optional(),
    payload: z.literal("service.zip"),
    sha256: z.string().regex(/^[a-f0-9]{64}$/),
    byte_size: z
      .number()
      .int()
      .positive()
      .max(128 * 1024 * 1024),
    expanded_size: z
      .number()
      .int()
      .positive()
      .max(512 * 1024 * 1024),
    files: z.record(z.string(), z.string().regex(/^[a-f0-9]{64}$/)),
  })
  .strict()
  .superRefine((value, ctx) => {
    const repo = value.id.slice(4);
    if (
      !value.source_revisions["fpl-core"] ||
      !value.source_revisions[repo] ||
      Object.keys(value.files).some((name) => !relative.safeParse(name).success)
    )
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: "Native source or file inventory is incomplete",
      });
    const command = {
      "dsh-visual-workshop": "fpl-visual",
      "dsh-video-editor": "fpl-video",
      "dsh-presentation-workshop": "fpl-presentation",
      "dsh-thought-workshop": "fpl-thought",
      "dsh-galgame-workshop": "fpl-galgame",
      "dsh-audio-annotation": "fpl-annotation",
    }[value.id];
    if (
      value.executable !== "bin/" + command ||
      value.package !==
        "@dsh-plugin-fpl/" + value.id ||
      !(value.executable in value.files) ||
      !(value.web_root + "/index.html" in value.files)
    )
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: "Native payload identity or entry points differ",
      });
    if (
      new Set(value.engines.map((engine) => engine.kind)).size !==
      value.engines.length
    )
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: "Duplicate native engine",
      });
    for (const engine of value.engines) {
      if (
        (engine.kind === "galgame" && value.id !== "dsh-galgame-workshop") ||
        (engine.kind === "video" && value.id !== "dsh-video-editor") ||
        (engine.kind === "presentation" &&
          (value.id !== "dsh-presentation-workshop" ||
            engine.script !== "engine.py")) ||
        (engine.kind === "media" && engine.script !== "engine.py") ||
        engine.directory !== "engines/" + engine.kind ||
        !(engine.directory + "/" + engine.script in value.files) ||
        !(engine.directory + "/uv.lock" in value.files) ||
        !(engine.directory + "/pyproject.toml" in value.files) ||
        (engine.export_script !== undefined &&
          (engine.kind !== "video" ||
            !(engine.directory + "/" + engine.export_script in value.files))) ||
        (engine.media_script !== undefined &&
          (engine.kind !== "video" ||
            !(engine.directory + "/" + engine.media_script in value.files)))
      )
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: "Native engine declaration is incomplete",
        });
    }
    if (
      value.media &&
      (!value.engines.some(
        (engine) =>
          engine.kind === "agent" ||
          (value.id === "dsh-video-editor" && engine.kind === "video") ||
          (engine.kind === "media"),
      ) ||
        !("media/manifest.json" in value.files) ||
        value.media.tools.some(
          (name) => !(value.media!.directory + "/" + name in value.files),
        ))
    )
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: "Native media declaration is incomplete",
      });
  });
export type NativeServiceManifest = z.infer<typeof nativeServiceManifestSchema>;
