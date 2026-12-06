import { useEffect, useRef, useState } from "react";
import { conversationFileUrl } from "../model/fileReferences";
import { referenceLimit } from "../model/references";
import type {
  Conversation,
  Detail,
  FilePreview,
  Reference,
  WorkFile,
} from "../model/protocol";

/** The app owns authenticated transport, selection epochs, identity and model preferences. */
export type ConversationAttachmentRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;
export type ConversationAttachmentSelection = {
  detail: Detail | null;
  getDetail: () => Detail | null;
  captureSelection: () => () => boolean;
  adopt: (detail: Detail) => void;
  addReference: (reference: Reference, isCurrent: () => boolean) => void;
  refreshList: () => Promise<unknown>;
  references: readonly Reference[];
  selectionPending: () => boolean;
  selectionSignal: () => AbortSignal;
};
async function readJson<T>(
  request: ConversationAttachmentRequest,
  path: string,
  init?: RequestInit,
): Promise<T> {
  const response = await request(path, init);
  if (!response.ok) throw new Error(`会话文件请求失败（${response.status}）`);
  return response.json();
}
export async function importConversationAttachment(
  request: ConversationAttachmentRequest,
  conversationId: string,
  file: File,
): Promise<Reference> {
  const form = new FormData();
  form.append("upload", file, file.name);
  const result = await readJson<WorkFile>(
    request,
    `/v1/amadeus/conversations/${conversationId}/imports`,
    { method: "POST", body: form },
  );
  return {
    id: `file:${result.name}`,
    application: "会话文件",
    name: result.name,
    value: `${Math.ceil(result.bytes / 1024)} KiB`,
    source: "imports",
  };
}
/** One window lifetime; all asynchronous UI changes retain the app's selection guards. */
export function useConversationAttachments({
  owner,
  conversations,
  keepModelSelection,
  setError,
  request: requestApi,
}: {
  owner: string;
  conversations: ConversationAttachmentSelection;
  keepModelSelection: (id: string) => void;
  setError: (message: string) => void;
  request: ConversationAttachmentRequest;
}) {
  const fetchApiJson = <T>(path: string, init?: RequestInit) =>
    readJson<T>(requestApi, path, init);
  const [importing, setImporting] = useState(false);
  const importingRef = useRef(false);
  const [filesOpen, setFilesOpen] = useState(false);
  const [workFiles, setWorkFiles] = useState<WorkFile[]>([]);
  const [filePreview, setFilePreview] = useState<FilePreview | null>(null);
  useEffect(() => () => {
    if (filePreview?.imageUrl) URL.revokeObjectURL(filePreview.imageUrl);
  }, [filePreview]);
  const listRequest = useRef<AbortController | undefined>(undefined);
  const previewRequest = useRef<AbortController | undefined>(undefined);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const {
    detail,
    getDetail,
    captureSelection,
    adopt,
    addReference,
    refreshList,
    references,
    selectionPending,
    selectionSignal,
  } = conversations;
  const conversationId = detail?.conversation.id;
  useEffect(() => {
    setFilesOpen(false);
    setWorkFiles([]);
    setFilePreview(null);
    return () => {
      listRequest.current?.abort();
      previewRequest.current?.abort();
    };
  }, [owner, conversationId]);

  const loadFiles = async (id: string, isCurrent: () => boolean) => {
    listRequest.current?.abort();
    const request = new AbortController();
    listRequest.current = request;
    try {
      const listing = await fetchApiJson<{ items: WorkFile[] }>(
        `/v1/amadeus/conversations/${id}/files`,
        { signal: request.signal },
      );
      if (!request.signal.aborted && isCurrent()) setWorkFiles(listing.items);
    } catch (cause) {
      if (!request.signal.aborted && isCurrent()) throw cause;
    }
  };
  const showFiles = async () => {
    setFilesOpen(!filesOpen);
    const id = getDetail()?.conversation.id;
    if (filesOpen || !id) return;
    try {
      await loadFiles(id, captureSelection());
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const closeFilePreview = () => {
    previewRequest.current?.abort();
    setFilePreview(null);
  };
  const previewFile = async (item: WorkFile) => {
    if (item.bytes > 50 * 1024 * 1024) {
      setError("预览文件不能超过 50 MiB");
      return;
    }
    const id = getDetail()?.conversation.id;
    if (!id) return;
    const isCurrent = captureSelection();
    previewRequest.current?.abort();
    const request = new AbortController();
    previewRequest.current = request;
    try {
      const response = await requestApi(
        conversationFileUrl(id, item.kind, item.name),
        {
          signal: request.signal,
        },
      );
      if (!response.ok) throw new Error(`会话文件请求失败（${response.status}）`);
      const blob = await response.blob();
      if (request.signal.aborted || !isCurrent()) return;
      if (blob.size > 50 * 1024 * 1024) throw new Error("预览文件不能超过 50 MiB");
      const contentType = (response.headers.get("Content-Type") || "").split(";")[0].trim().toLowerCase();
      const images: Record<string, string> = {png:"image/png", jpg:"image/jpeg", jpeg:"image/jpeg", webp:"image/webp", gif:"image/gif", avif:"image/avif", bmp:"image/bmp"};
      const extension = item.name.split(".").at(-1)?.toLowerCase() || "";
      const imageType = Object.values(images).includes(contentType) ? contentType :
        (!contentType || contentType === "application/octet-stream") ? images[extension] : undefined;
      if (imageType) {
        setFilePreview({conversationId:id, name:item.name, text:"", imageUrl:URL.createObjectURL(new Blob([blob], {type:imageType}))});
        return;
      }
      if (blob.size > 1024 * 1024) throw new Error("文本预览文件不能超过 1 MiB；可以下载原文件。");
      if (!contentType.startsWith("text/") && !/json|xml|yaml/.test(contentType) && !/^(txt|md|markdown|json|yaml|yml|csv|tsv|log|js|ts|py|go|html|css|svg)$/.test(extension))
        throw new Error("此格式暂不支持预览，请下载原文件。");
      const text = new TextDecoder("utf-8", {fatal:true}).decode(await blob.arrayBuffer());
      if (!request.signal.aborted && isCurrent())
        setFilePreview({ conversationId: id, name: item.name, text });
    } catch (cause) {
      if (!request.signal.aborted && isCurrent())
        setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const downloadFile = async (item: WorkFile) => {
    const id = getDetail()?.conversation.id;
    if (!id) return;
    const isCurrent = captureSelection();
    try {
      const response = await requestApi(
        conversationFileUrl(id, item.kind, item.name),
        {
          signal: selectionSignal(),
        },
      );
      const blob = await response.blob();
      if (!isCurrent()) return;
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = item.name;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
    } catch (cause) {
      if (isCurrent())
        setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const importAttachments = async (files: File[], isBusy: () => boolean) => {
    if (!files.length || isBusy() || importingRef.current) return;
    if (selectionPending()) {
      setError("正在打开对话，请稍后重新导入附件。");
      return;
    }
    let available = referenceLimit - references.length;
    if (available <= 0) {
      setError(`每轮最多引用 ${referenceLimit} 项。`);
      return;
    }
    importingRef.current = true;
    setImporting(true);
    setError("");
    let isCurrent = captureSelection();
    const failures: string[] = [];
    try {
      let current = getDetail();
      for (const file of files) {
        if (!isCurrent()) break;
        if (file.size > 50 * 1024 * 1024) {
          failures.push(`${file.name}：单个文件不能超过 50 MiB`);
          continue;
        }
        if (available <= 0) {
          failures.push(`${file.name}：已达到引用上限`);
          continue;
        }
        try {
          if (!current) {
            const created = await fetchApiJson<Conversation>(
              "/v1/amadeus/conversations",
              { method: "POST" },
            );
            if (!isCurrent()) break;
            keepModelSelection(created.id);
            current = { conversation: created, messages: [], actions: [] };
            adopt(current);
            isCurrent = captureSelection();
            void refreshList().catch(() => {});
          }
          const reference = await importConversationAttachment(
            requestApi,
            current.conversation.id,
            file,
          );
          if (!isCurrent()) break;
          addReference(reference, isCurrent);
          available--;
        } catch (cause) {
          failures.push(
            `${file.name}：${cause instanceof Error ? cause.message : String(cause)}`,
          );
          if (!current) break;
        }
      }
      if (current && filesOpen && isCurrent()) {
        try {
          await loadFiles(current.conversation.id, isCurrent);
        } catch {
          if (isCurrent())
            failures.push("会话文件列表读取失败，请重新打开列表。");
        }
      }
      if (failures.length && isCurrent()) setError(failures.join("；"));
    } finally {
      importingRef.current = false;
      setImporting(false);
    }
  };

  return {
    importing,
    isImporting: () => importingRef.current,
    fileInputRef,
    filesOpen,
    setFilesOpen,
    workFiles,
    filePreview:
      filePreview?.conversationId === conversationId ? filePreview : null,
    closeFilePreview,
    showFiles,
    previewFile,
    downloadFile,
    importAttachments,
  };
}
