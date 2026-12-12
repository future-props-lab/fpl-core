import type { CharacterDocument } from "@fpl/live2d-pose";
import type { AssistantAvatarState as AvatarState } from "@fpl/core-ui/assistant-ui";

const avatarStates: AvatarState[] = [
  "idle",
  "listening",
  "thinking",
  "tool",
  "success",
  "error",
  "paused",
];

export type AvatarModel = {
  document: CharacterDocument;
  urls: Map<string, string>;
};

export type ReadAvatarPackage = (
  url: string,
  signal: AbortSignal,
) => Promise<Record<string, Uint8Array>>;

function parseModel(files: Record<string, Uint8Array>): AvatarModel {
  const manifestFile = files["manifest.json"];
  if (!manifestFile) throw new Error("Amadeus 模型缺少清单");
  const manifest = JSON.parse(new TextDecoder().decode(manifestFile)) as {
    format?: string;
    version?: number;
    document?: CharacterDocument;
  };
  if (
    manifest.format !== "fpllive2d" ||
    ![2, 3].includes(manifest.version ?? -1) ||
    !manifest.document
  )
    throw new Error("Amadeus 模型格式无效");
  const document = manifest.document;
  if (
    document.parts.length === 0 ||
    document.parts.length > 128 ||
    !avatarStates.every((state) => {
      const binding = document.stateBindings[state];
      return (
        binding?.motionId &&
        binding.expressionId &&
        document.motions.some((motion) => motion.id === binding.motionId) &&
        document.expressions.some(
          (expression) => expression.id === binding.expressionId,
        )
      );
    })
  )
    throw new Error("Amadeus 模型状态绑定不完整");
  const urls = new Map<string, string>();
  try {
    for (const assetId of new Set(document.parts.map((part) => part.assetId))) {
      const bytes = files[`assets/${assetId}.png`];
      if (!bytes) throw new Error(`Amadeus 模型素材缺失：${assetId}`);
      urls.set(
        assetId,
        URL.createObjectURL(
          new Blob([Uint8Array.from(bytes)], { type: "image/png" }),
        ),
      );
    }
  } catch (error) {
    for (const url of urls.values()) URL.revokeObjectURL(url);
    throw error;
  }
  return { document, urls };
}

type Request = {
  controller: AbortController;
  users: number;
  result: Promise<AvatarModel>;
};

/** Pending reads are shared by the portrait and the stage. Each host keeps its own cache. */
export function createAvatarLoader(read: ReadAvatarPackage) {
  const pending = new Map<string, Request>();
  const loaded = new Map<string, AvatarModel>();
  function start(url: string): Request {
    const controller = new AbortController();
    const result = read(url, controller.signal)
      .then((files) => {
        controller.signal.throwIfAborted();
        const model = parseModel(files);
        loaded.set(url, model);
        return model;
      })
      .finally(() => {
        if (pending.get(url)?.controller === controller) pending.delete(url);
      });
    const request = { controller, result, users: 0 };
    pending.set(url, request);
    return request;
  }
  return async function load(url: string, signal: AbortSignal) {
    signal.throwIfAborted();
    const existing = loaded.get(url);
    if (existing) return existing;
    const request = pending.get(url) ?? start(url);
    request.users++;
    const leave = () => {
      if (--request.users === 0 && pending.get(url) === request) {
        pending.delete(url);
        request.controller.abort();
      }
    };
    signal.addEventListener("abort", leave, { once: true });
    try {
      return await request.result;
    } finally {
      signal.removeEventListener("abort", leave);
    }
  };
}
export function boundPose(document: CharacterDocument, state: AvatarState) {
  const binding = document.stateBindings[state];
  const motion = document.motions.find((item) => item.id === binding.motionId);
  if (!motion || !binding.expressionId)
    throw new Error(`Amadeus 状态无效：${state}`);
  return {
    motion,
    expressionId: binding.expressionId,
    playback: binding.playback,
  };
}
