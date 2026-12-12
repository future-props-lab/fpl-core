import { useLayoutEffect, useRef } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import type {
  AssistantWindowProps,
  AssistantWindowController,
} from "./windowPorts";
type Controls = Pick<
  AssistantWindowController,
  | "filesOpen"
  | "setFilesOpen"
  | "detail"
  | "workFiles"
  | "previewFile"
  | "downloadFile"
  | "setError"
>;
export function AssistantWindowFiles({
  controller,
  openFolder,
}: {
  controller: Controls;
  openFolder: AssistantWindowProps["openFolder"];
}) {
  const {
    filesOpen,
    setFilesOpen,
    detail,
    workFiles,
    previewFile,
    downloadFile,
    setError,
  } = controller;
  const conversationId = detail?.conversation.id;
  const opening = useRef<symbol | null>(null);
  useLayoutEffect(() => {
    return () => {
      opening.current = null;
    };
  }, [filesOpen, conversationId, openFolder]);

  async function openDirectory() {
    if (!filesOpen || !conversationId || !openFolder || opening.current) return;
    const attempt = Symbol();
    opening.current = attempt;
    try {
      await openFolder(conversationId);
    } catch (cause) {
      if (opening.current === attempt)
        setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      if (opening.current === attempt) opening.current = null;
    }
  }

  return (
    <Dialog.Root open={filesOpen} onOpenChange={setFilesOpen}>
      <Dialog.Portal>
        <Dialog.Overlay className="amadeus-files-overlay" />
        <Dialog.Content className="amadeus-files" aria-label="会话文件">
          <div className="amadeus-capabilities-head">
            <Dialog.Title>会话文件</Dialog.Title>
            <button
              aria-label="收起会话文件"
              onClick={() => setFilesOpen(false)}
            >
              <X size={15} />
            </button>
          </div>
          {!detail && <p>新建对话后可导入文件。</p>}
          {conversationId && openFolder && (
            <button type="button" onClick={openDirectory}>
              在访达中打开目录
            </button>
          )}
          {!workFiles.length && <p>暂无文件</p>}
          {workFiles.map((item) => (
            <div className="amadeus-file-row" key={`${item.kind}/${item.name}`}>
              <span>
                {item.kind} / {item.name} · {Math.ceil(item.bytes / 1024)} KiB
              </span>
              <button
                onClick={() => {
                  setFilesOpen(false);
                  void previewFile(item);
                }}
              >
                预览
              </button>
              <button onClick={() => void downloadFile(item)}>下载</button>
            </div>
          ))}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
