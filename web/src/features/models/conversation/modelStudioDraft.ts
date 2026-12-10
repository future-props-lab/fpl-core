import type { StudioMedia } from "./modelStudioComponents";
export type StudioPending = { request_id: string; body: unknown };
export type StudioPendingInput = {
  task: string;
  request_id: string;
  text: string;
  parts: { type: string; resource_id: string }[];
};
export type StudioDraft = {
  version: 1;
  prompt: string;
  parameters: string;
  parameterMemory?: Record<string, string>;
  omittedMedia?: string[];
  modelId: string;
  capability: string;
  media: StudioMedia[];
  pending: StudioPending | null;
  pendingInput: StudioPendingInput | null;
  taskId: string;
};
export function studioDraftKey(application: string, account: string) {
  return `fpl:model-studio:${JSON.stringify([application, account])}`;
}
/** Keep uncertain submission IDs across page updates; never store credentials. */
export function readStudioDraft(
  storage: Pick<Storage, "getItem">,
  key: string,
): StudioDraft | null {
  const raw = storage.getItem(key);
  if (!raw) return null;
  const value = JSON.parse(raw) as StudioDraft;
  if (
    value.version !== 1 ||
    [
      value.prompt,
      value.parameters,
      value.modelId,
      value.capability,
      value.taskId,
    ].some((x) => typeof x !== "string") ||
    (value.parameterMemory != null && (typeof value.parameterMemory !== "object" || Array.isArray(value.parameterMemory) || Object.values(value.parameterMemory).some(v => typeof v !== "string"))) ||
    (value.omittedMedia != null && (!Array.isArray(value.omittedMedia) || value.omittedMedia.some(v => typeof v !== "string"))) ||
    !Array.isArray(value.media) ||
    value.media.some(
      (x) =>
        !x ||
        typeof x.id !== "string" ||
        typeof x.name !== "string" ||
        typeof x.mime_type !== "string",
    ) ||
    (value.pending && typeof value.pending.request_id !== "string") ||
    (value.pendingInput &&
      (typeof value.pendingInput.task !== "string" ||
        typeof value.pendingInput.request_id !== "string" ||
        typeof value.pendingInput.text !== "string" ||
        !Array.isArray(value.pendingInput.parts)))
  )
    throw new Error("工作台草稿无法读取，原记录已保留。请先核对浏览器存储。");
  return value;
}
export function writeStudioDraft(
  storage: Pick<Storage, "setItem">,
  key: string,
  value: StudioDraft,
) {
  storage.setItem(key, JSON.stringify(value));
}
