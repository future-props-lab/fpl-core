import type { WorkFile } from "../model/protocol";

export type PreviewMode = "media" | "text";
const MiB = 1024 * 1024;
export const attachmentSizeLimit = 50 * MiB;
const imageTypes = new Map([
  ["png", "image/png"],
  ["jpg", "image/jpeg"],
  ["jpeg", "image/jpeg"],
  ["webp", "image/webp"],
  ["gif", "image/gif"],
  ["avif", "image/avif"],
  ["bmp", "image/bmp"],
]);
const legacyLimit = "预览文件不能超过 1 MiB";
const mediaLimit = "预览文件不能超过 50 MiB";
const textLimit = "文本预览文件不能超过 1 MiB；可以下载原文件。";

export function checkPreviewSize(bytes: number, mode: PreviewMode) {
  if (mode === "text" && bytes > MiB) throw new Error(legacyLimit);
  if (bytes > attachmentSizeLimit) throw new Error(mediaLimit);
}

// A listing or Content-Length can understate the decoded response size.
async function readBounded(
  response: Response,
  signal: AbortSignal,
  limit: number,
  message: string,
) {
  const reader = response.body?.getReader();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  if (!reader) return chunks;
  let bytes = 0;
  const cancel = () => {
    void reader.cancel().catch(() => {});
  };
  signal.addEventListener("abort", cancel, { once: true });
  try {
    signal.throwIfAborted();
    while (true) {
      const { value, done } = await reader.read();
      signal.throwIfAborted();
      if (done) return chunks;
      bytes += value.byteLength;
      if (bytes > limit) throw new Error(message);
      chunks.push(value);
    }
  } catch (error) {
    cancel();
    throw error;
  } finally {
    signal.removeEventListener("abort", cancel);
    reader.releaseLock();
  }
}

export async function readAttachmentPreview(
  response: Response,
  item: WorkFile,
  mode: PreviewMode,
  signal: AbortSignal,
) {
  const type = (response.headers.get("Content-Type") || "")
    .split(";")[0]
    .trim()
    .toLowerCase();
  const extension = item.name.split(".").at(-1)?.toLowerCase() || "";
  const image =
    mode === "text"
      ? undefined
      : !type || type === "application/octet-stream"
        ? imageTypes.get(extension)
        : [...imageTypes.values()].includes(type)
          ? type
          : undefined;
  const chunks = await readBounded(
    response,
    signal,
    image ? attachmentSizeLimit : MiB,
    mode === "text" ? legacyLimit : image ? mediaLimit : textLimit,
  );
  if (image) return new Blob(chunks, { type: image });
  if (
    mode === "media" &&
    !type.startsWith("text/") &&
    !/json|xml|yaml/.test(type) &&
    !/^(txt|md|markdown|json|yaml|yml|csv|tsv|log|js|ts|py|go|html|css|svg)$/.test(
      extension,
    )
  )
    throw new Error("此格式暂不支持预览，请下载原文件。");
  // A character may cross the boundary of two response chunks.
  const decoder = new TextDecoder("utf-8", { fatal: mode === "media" });
  let text = "";
  for (const chunk of chunks) text += decoder.decode(chunk, { stream: true });
  return text + decoder.decode();
}
