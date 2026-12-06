import { clipboardAttachments } from "../model/fileReferences";
import { referenceKey, referenceLimit } from "../model/references";
import type { Reference } from "../model/protocol";
import { MessageSelection } from "./MessageActions";
import type { MessageActions } from "./useMessageActions";
import { UsageIndicators } from "./UsageIndicators";
import { ComposerAttachments } from "./ComposerAttachments";
import { ComposerTools } from "./ComposerTools";
import { ComposerModels } from "./ComposerModels";
import { ComposerActions } from "./ComposerActions";
import { AttachmentReference } from "./AttachmentReference";
import type { AssistantWindowProps } from "./windowPorts";
type Props = Pick<
  AssistantWindowProps,
  "controller" | "ProjectPicker" | "owner" | "writable" | "standalone"
> & {
  composerStatus: string;
  messageActions: MessageActions;
  openReference: (ref: Reference) => void;
  attachSelection: () => boolean;
};
export function AssistantWindowComposer({
  controller,
  ProjectPicker,
  owner,
  writable,
  standalone = false,
  composerStatus,
  messageActions,
  openReference,
  attachSelection,
}: Props) {
  const {
    detail,
    error,
    runs,
    activeRun,
    projects,
    setProjects,
    busy,
    fileInputRef,
    importing,
    importAttachments,
    references,
    setReferences,
    draft,
    setDraft,
    setError,
    send,
    mode,
    setMode,
    loaded,
    showFiles,
    showAvatarState,
    bridge,
    openCapabilities,
  } = controller;
  const conversationId = detail?.conversation.id;
  if (detail?.conversation.observation_only)
    return (
      <div className="amadeus-bottom">
        {error && <div className="amadeus-error" role="alert">{error}</div>}
        <div className="amadeus-composer-status" role="status">迁入历史只读，原状态与未知任务保留。</div>
        <button className="btn" onClick={() => void showFiles()}>会话文件</button>
      </div>
    );
  return (
    <div className="amadeus-bottom">
      {error && (
        <div className="amadeus-error" role="alert">
          {error}
        </div>
      )}
      <div className="amadeus-composer-meta">
        <div className="amadeus-composer-status" role="status">
          {composerStatus}
        </div>
        <MessageSelection actions={messageActions} />
        <UsageIndicators
          key={conversationId}
          conversationId={conversationId}
          runs={runs}
          active={activeRun}
        />
      </div>
      <div className="amadeus-composer">
        <div className="amadeus-project-controls">
          <ProjectPicker
            owner={owner}
            selected={projects}
            onChange={setProjects}
            disabled={busy}
          />
        </div>
        <ComposerAttachments
          input={fileInputRef}
          importing={importing}
          importFiles={importAttachments}
        />
        {references.length > 0 && (
          <div className="amadeus-pending-refs">
            {references.map((item, index) => (
              <AttachmentReference
                key={referenceKey(item)}
                reference={item}
                conversationId={conversationId}
                onOpen={openReference}
                onRemove={() =>
                  setReferences((previous) =>
                    previous.filter((_, at) => at !== index),
                  )
                }
              />
            ))}
          </div>
        )}
        <textarea
          aria-label="向 Amadeus 提问"
          placeholder={
            standalone
              ? "描述你想在工坊项目里完成的工作…"
              : "描述你的想法，或引用工坊里的项目元素…"
          }
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onPaste={(event) => {
            const files = clipboardAttachments(event.clipboardData);
            if (!files.length) return;
            event.preventDefault();
            if (importing) {
              setError("请等附件导入完成后再粘贴。");
              return;
            }
            void importAttachments(files);
          }}
          onKeyDown={(event) => {
            if (
              event.key === "Enter" &&
              !event.shiftKey &&
              !event.nativeEvent.isComposing
            ) {
              event.preventDefault();
              void send();
            }
          }}
        />
        <div className="amadeus-toolbar">
          <ComposerTools
            busy={importing}
            modeLocked={busy}
            standalone={standalone}
            atReferenceLimit={references.length >= referenceLimit}
            mode={mode}
            setMode={setMode}
            loaded={loaded.length}
            attachFile={() => fileInputRef.current?.click()}
            showFiles={() => void showFiles()}
            attachSelection={attachSelection}
            pick={() => {
              showAvatarState("listening");
              void bridge
                .setAmadeusPickMode(true, references.length + 1)
                .then((started) => {
                  if (!started) showAvatarState("idle");
                })
                .catch(() => showAvatarState("idle"));
            }}
            openCapabilities={() => void openCapabilities()}
          />
        </div>
        <div className="amadeus-composer-footer">
          <ComposerModels controls={controller} writable={writable} />
          <ComposerActions controls={controller} />
        </div>
      </div>
    </div>
  );
}
