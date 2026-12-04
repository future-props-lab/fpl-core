import type { FileBrowserItem } from "./fileBrowserTypes";
export const kindNames: Record<string, string> = {
  image: "图片",
  video: "视频",
  audio: "音频",
  pdf: "PDF",
  text: "文本",
  file: "文件",
};
export function sizeLabel(size: number) {
  return size < 1024
    ? `${size} B`
    : size < 1024 ** 2
      ? `${(size / 1024).toFixed(1)} KB`
      : size < 1024 ** 3
        ? `${(size / 1024 ** 2).toFixed(1)} MB`
        : `${(size / 1024 ** 3).toFixed(1)} GB`;
}
export function fileAccepted(item: FileBrowserItem, accept = "") {
  return (
    !accept ||
    accept.split(",").some((raw) => {
      const token = raw.trim().toLowerCase();
      return token.startsWith(".")
        ? item.name.toLowerCase().endsWith(token)
        : token.endsWith("/*")
          ? item.mimeType.toLowerCase().startsWith(token.slice(0, -1))
          : item.mimeType.toLowerCase() === token;
    })
  );
}
