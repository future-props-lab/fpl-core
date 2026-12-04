import type { WorkFile } from "./protocol";
const clipboardExtensions: Record<string, string> = {
  "image/png": "png",
  "image/jpeg": "jpg",
  "image/webp": "webp",
  "image/gif": "gif",
  "image/bmp": "bmp",
  "image/tiff": "tiff",
  "image/svg+xml": "svg",
  "image/avif": "avif",
};

export function conversationFileUrl(
  conversationId: string,
  kind: WorkFile["kind"],
  name: string,
): string {
  return `/v1/amadeus/conversations/${encodeURIComponent(conversationId)}/files/${encodeURIComponent(kind)}/${encodeURIComponent(name)}`;
}

export function clipboardAttachments(clipboard: DataTransfer): File[] {
  const files = Array.from(clipboard.files);
  const entries = files.length
    ? files
    : Array.from(clipboard.items).flatMap((item) => {
        const file = item.kind === "file" ? item.getAsFile() : null;
        return file ? [file] : [];
      });
  return entries.map((file) => {
    const extension = clipboardExtensions[file.type];
    if (extension && (!file.name || /^image\.[a-z0-9]+$/i.test(file.name))) {
      return new File([file], `剪贴图像-${crypto.randomUUID()}.${extension}`, {
        type: file.type,
      });
    }
    return file;
  });
}
