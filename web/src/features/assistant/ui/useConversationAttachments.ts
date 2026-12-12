import { useLayoutEffect, useRef, useState, type SetStateAction } from "react";
import { conversationFileUrl } from "../model/fileReferences";
import {
  attachmentSizeLimit,
  checkPreviewSize,
  readAttachmentPreview,
  type PreviewMode,
} from "./attachmentPreview";
import { referenceKey, referenceLimit } from "../model/references";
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
function checkStatus(response: Response) {
  if (!response.ok) throw new Error(`会话文件请求失败（${response.status}）`);
}
async function readJson<T>(
  request: ConversationAttachmentRequest,
  path: string,
  init?: RequestInit,
): Promise<T> {
  const response = await request(path, init);
  checkStatus(response);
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
  previewMode = "media",
}: {
  owner: string;
  conversations: ConversationAttachmentSelection;
  keepModelSelection: (id: string) => void;
  setError: (message: string) => void;
  request: ConversationAttachmentRequest;
  previewMode?: PreviewMode;
}) {
  const fetchApiJson = <T>(path: string, init?: RequestInit) =>
    readJson<T>(requestApi, path, init);
  const [importing, setImporting] = useState(false);
  const batch = useRef<{ id?: string } | null>(null);
  const [filesOpen, renderFilesOpen] = useState(false);
  const [workFiles, setWorkFiles] = useState<WorkFile[]>([]);
  const [filePreview, setFilePreview] = useState<FilePreview | null>(null);
  const open = useRef(false);
  const reads = useRef<AbortController | null>(null);
  const downloads = useRef(new Map<string, number>());
  const previewUrl = useRef<string | undefined>(undefined);
  const releasePreview = () => {
    if (previewUrl.current) URL.revokeObjectURL(previewUrl.current);
    previewUrl.current = undefined;
  };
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
  // A retained file button must not look up its old filename in a new selection.
  const fromThisSelection = captureSelection();
  const latestReferences = useRef(references);
  useLayoutEffect(() => {
    latestReferences.current = references;
  }, [references]);

  // Posted writes run to completion, but no longer own the current window.
  useLayoutEffect(
    () => () => {
      batch.current = null;
    },
    [owner],
  );
  useLayoutEffect(() => {
    if (batch.current?.id !== conversationId) batch.current = null;
    if (!batch.current) setImporting(false);
  }, [owner, conversationId]);
  useLayoutEffect(() => {
    const scope = new AbortController();
    reads.current = scope;
    const urls = downloads.current;
    open.current = false;
    renderFilesOpen(false);
    setWorkFiles([]);
    setFilePreview(null);
    return () => {
      scope.abort();
      reads.current = null;
      releasePreview();
      for (const [url, timer] of urls) {
        window.clearTimeout(timer);
        URL.revokeObjectURL(url);
      }
      urls.clear();
    };
  }, [owner, conversationId, previewMode]);

  const readSignal = (request?: AbortController) => {
    if (!reads.current) return AbortSignal.abort();
    const signals = [reads.current.signal, selectionSignal()];
    if (request) signals.push(request.signal);
    return AbortSignal.any(signals);
  };
  const setFilesOpen = (value: SetStateAction<boolean>) => {
    if (!fromThisSelection()) return;
    open.current = typeof value === "function" ? value(open.current) : value;
    if (!open.current) {
      listRequest.current?.abort();
      setWorkFiles([]);
    }
    renderFilesOpen(open.current);
  };
  const loadFiles = async (
    id: string,
    isCurrent: () => boolean,
    report: (message: string) => void,
  ) => {
    listRequest.current?.abort();
    const request = new AbortController();
    listRequest.current = request;
    const signal = readSignal(request);
    if (signal.aborted) return;
    try {
      const listing = await fetchApiJson<{ items: WorkFile[] }>(
        `/v1/amadeus/conversations/${id}/files`,
        { signal },
      );
      if (!signal.aborted && isCurrent()) setWorkFiles(listing.items);
    } catch (cause) {
      if (!signal.aborted && isCurrent())
        report(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const showFiles = async () => {
    if (!fromThisSelection()) return;
    setFilesOpen(!open.current);
    const id = getDetail()?.conversation.id;
    if (open.current && id) await loadFiles(id, captureSelection(), setError);
  };
  const closeFilePreview = () => {
    if (!fromThisSelection()) return;
    previewRequest.current?.abort();
    releasePreview();
    setFilePreview(null);
  };
  const previewFile = async (item: WorkFile) => {
    if (!fromThisSelection()) return;
    closeFilePreview();
    const id = getDetail()?.conversation.id;
    if (!id) return;
    const isCurrent = captureSelection();
    const request = new AbortController();
    previewRequest.current = request;
    const signal = readSignal(request);
    if (signal.aborted) return;
    try {
      checkPreviewSize(item.bytes, previewMode);
      const response = await requestApi(
        conversationFileUrl(id, item.kind, item.name),
        { signal },
      );
      if (signal.aborted || !isCurrent()) return;
      checkStatus(response);
      const content = await readAttachmentPreview(
        response,
        item,
        previewMode,
        signal,
      );
      if (signal.aborted || !isCurrent()) return;
      const base = { conversationId: id, name: item.name };
      if (typeof content === "string") {
        setFilePreview({ ...base, text: content });
      } else {
        // React can batch two results and skip committing the first one.
        const imageUrl = URL.createObjectURL(content);
        previewUrl.current = imageUrl;
        setFilePreview({ ...base, text: "", imageUrl });
      }
    } catch (cause) {
      if (!signal.aborted && isCurrent())
        setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const downloadFile = async (item: WorkFile) => {
    if (!fromThisSelection()) return;
    const id = getDetail()?.conversation.id;
    if (!id) return;
    const isCurrent = captureSelection();
    const signal = readSignal();
    if (signal.aborted) return;
    try {
      const response = await requestApi(
        conversationFileUrl(id, item.kind, item.name),
        { signal },
      );
      if (signal.aborted || !isCurrent()) return;
      checkStatus(response);
      const blob = await response.blob();
      if (signal.aborted || !isCurrent()) return;
      const anchor = document.createElement("a");
      const url = URL.createObjectURL(blob);
      const timer = window.setTimeout(() => {
        downloads.current.delete(url);
        URL.revokeObjectURL(url);
      }, 30_000);
      downloads.current.set(url, timer);
      try {
        anchor.href = url;
        anchor.download = item.name;
        anchor.click();
      } catch (error) {
        window.clearTimeout(timer);
        downloads.current.delete(url);
        URL.revokeObjectURL(url);
        throw error;
      }
    } catch (cause) {
      if (!signal.aborted && isCurrent())
        setError(cause instanceof Error ? cause.message : String(cause));
    }
  };
  const importAttachments = async (files: File[], isBusy: () => boolean) => {
    if (
      !fromThisSelection() ||
      !reads.current ||
      !files.length ||
      isBusy() ||
      batch.current
    )
      return;
    if (selectionPending()) {
      setError("正在打开对话，请稍后重新导入附件。");
      return;
    }
    // React may defer a reference render or another picker may add a reference.
    const added = new Set<string>();
    const hasSpace = () =>
      new Set([...latestReferences.current.map(referenceKey), ...added]).size <
      referenceLimit;
    if (!hasSpace()) {
      setError(`每轮最多引用 ${referenceLimit} 项。`);
      return;
    }
    const job = { id: conversationId };
    batch.current = job;
    setImporting(true);
    setError("");
    let selected = captureSelection();
    const isCurrent = () => batch.current === job && selected();
    const failures: string[] = [];
    try {
      let current = getDetail();
      for (const file of files) {
        if (!isCurrent()) break;
        if (file.size > attachmentSizeLimit) {
          failures.push(`${file.name}：单个文件不能超过 50 MiB`);
          continue;
        }
        if (!hasSpace()) {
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
            const next = { conversation: created, messages: [], actions: [] };
            // adopt synchronously advances the app selection, including its signal.
            job.id = created.id;
            adopt(next);
            selected = captureSelection();
            if (!isCurrent() || getDetail()?.conversation.id !== created.id)
              break;
            current = next;
            void refreshList().catch(() => {});
            if (!hasSpace()) {
              failures.push(`${file.name}：已达到引用上限`);
              continue;
            }
          }
          const reference = await importConversationAttachment(
            requestApi,
            current.conversation.id,
            file,
          );
          if (!isCurrent()) break;
          if (
            !hasSpace() &&
            !latestReferences.current.some(
              (ref) => referenceKey(ref) === referenceKey(reference),
            )
          ) {
            failures.push(`${file.name}：已达到引用上限`);
            continue;
          }
          addReference(reference, isCurrent);
          added.add(referenceKey(reference));
        } catch (cause) {
          failures.push(
            `${file.name}：${cause instanceof Error ? cause.message : String(cause)}`,
          );
          if (!current) break;
        }
      }
      if (current && open.current && isCurrent()) {
        await loadFiles(current.conversation.id, isCurrent, () =>
          failures.push("会话文件列表读取失败，请重新打开列表。"),
        );
      }
      if (failures.length && isCurrent()) setError(failures.join("；"));
    } finally {
      if (batch.current === job) {
        batch.current = null;
        setImporting(false);
      }
    }
  };

  return {
    importing,
    isImporting: () => batch.current !== null,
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
