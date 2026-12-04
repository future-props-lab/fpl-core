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
  localBrowser,
  openFolder,
}: {
  controller: Controls;
  localBrowser: boolean;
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
          {detail && localBrowser && (
            <button
              onClick={() =>
                void openFolder(detail.conversation.id).catch((cause) =>
                  setError(
                    cause instanceof Error ? cause.message : String(cause),
                  ),
                )
              }
            >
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
