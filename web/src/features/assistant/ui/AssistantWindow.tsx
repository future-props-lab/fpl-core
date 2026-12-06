import { AssistantWindowReference } from "./WindowReference";
import { AssistantWindowHeader } from "./WindowHeader";
import { AssistantWindowHistory } from "./WindowHistory";
import { AssistantWindowFiles } from "./WindowFiles";
import { AssistantWindowComposer } from "./WindowComposer";
import { avatarStateLabels, composerPresentation } from "./windowPresentation";
import * as Tooltip from "@radix-ui/react-tooltip";
import { useEffect, useMemo, useRef, useState } from "react";
import { ConfirmDialog } from "../../../shared/ui/ConfirmDialog";
import type { Reference } from "../model/protocol";
import {
  ActivityFeed,
  ExecutionInspector,
  FileInspector,
} from "./ActivityFeed";
import { buildDisplayTimeline } from "../model/displayTimeline";
import {
  mergeReferences,
  referenceKey,
  referenceLimit,
} from "../model/references";
import { CapabilityDialog } from "./CapabilityDialog";
import { TranscriptViewport } from "./TranscriptViewport";
import { useMessageActions } from "./useMessageActions";
import { AssistantMediaProvider } from "./media";
import type { AssistantWindowProps } from "./windowPorts";
import { ActionExecution } from "./ActionExecution";
import type { ActionExecutionState } from "../application/approval";
/** Account-keyed view lifetime; controllers, persistence and host actions remain outside. */
export function AssistantWindow(props: AssistantWindowProps) {
  return (
    <AssistantMediaProvider key={props.owner} port={props.media}>
      <Tooltip.Provider delayDuration={260} disableHoverableContent>
        <AssistantWindowContent {...props} />
      </Tooltip.Provider>
    </AssistantMediaProvider>
  );
}
function AssistantWindowContent({
  owner,
  writable,
  localBrowser,
  appearance,
  controller,
  Avatar,
  ProjectPicker,
  workshopImage,
  openFolder,
  standalone = false,
  splitLayout,
}: AssistantWindowProps) {
  const [stageOpen, setStageOpen] = useState(false);
  const [railOpen, setRailOpen] = useState(() => window.innerWidth >= 700);
  const [inspectorConversation, setInspectorConversation] = useState<string>();
  const [selectedTool, setSelectedTool] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const frame = useRef<HTMLDivElement>(null);
  const railFits = useRef(window.innerWidth >= 700);
  useEffect(() => {
    const element = frame.current;
    if (!element) return;
    const onResize = () => {
      const width = element.clientWidth || window.innerWidth;
      const nextRail = width >= 700;
      if (railFits.current !== nextRail) {
        railFits.current = nextRail;
        setRailOpen(nextRail);
      }
    };
    onResize();
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", onResize);
      return () => window.removeEventListener("resize", onResize);
    }
    const observer = new ResizeObserver(onResize);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const {
    bridge,
    detail,
    references,
    setReferences,
    setDraft,
    runs,
    busy,
    activeRun,
    error,
    setError,
    capabilitiesOpen,
    setCapabilitiesOpen,
    toolApis,
    mcpServers,
    skills,
    loaded,
    setLoaded,
    deleteItem,
    setDeleteItem,
    filePreview,
    closeFilePreview,
    scriptAvailable,
    registeredOperations,
    previewReference,
    setPreviewReference,
    avatarState,
    open,
    decideApproval,
    reviseApproval,
    reviseArtifact,
    answerQuestion,
    continueRun,
    remove,
    startFromHistory,
  } = controller;
  const conversationWritable = writable && !detail?.conversation.observation_only;
  const messageActions = useMessageActions({
    scopeKey: owner,
    detail,
    busy,
    writable: conversationWritable,
    frame,
    onPin: controller.pinMessage,
    onFork: async (source, message, request) => {
      const branch = await controller.forkMessage(source, message, request);
      if (standalone && branch) {
        const url = new URL(window.location.href);
        url.searchParams.set("conversation", branch);
        window.history.replaceState(window.history.state, "", url);
      }
    },
  });
  const actionExecution =
    controller.actionExecution?.conversationId === detail?.conversation.id
      ? controller.actionExecution
      : null;
  const actionViews = useMemo(() => {
    const items = new Map<string, ActionExecutionState>();
    for (const action of detail?.actions ?? []) {
      if (action.status === "running")
        items.set(action.id, {
          conversationId: detail!.conversation.id,
          actionId: action.id,
          toolName: action.tool_name,
          status: "running",
          cancelling: false,
          output:
            typeof action.result?.output === "string"
              ? action.result.output
              : "",
        });
    }
    if (actionExecution) items.set(actionExecution.actionId, actionExecution);
    return [...items.values()];
  }, [detail, actionExecution]);
  const presentedDetail = useMemo(() => {
    if (!detail || !actionExecution || actionExecution.status !== "running")
      return detail;
    return {
      ...detail,
      actions: detail.actions.map((action) =>
        action.id === actionExecution.actionId
          ? { ...action, status: "running" }
          : action,
      ),
    };
  }, [detail, actionExecution]);
  const display = useMemo(
    () =>
      presentedDetail ? buildDisplayTimeline(presentedDetail, runs) : null,
    [presentedDetail, runs],
  );
  const hasExecution = !!display?.tools.length;
  const attachSelection = () => {
    const selected = bridge.selectedAmadeusElements();
    if (!selected.length) {
      setError("请先在工坊中选中要引用的元素");
      return false;
    }
    const next = mergeReferences(references, selected);
    setReferences(next);
    setError(
      next.length < new Set([...references, ...selected].map(referenceKey)).size
        ? `本轮最多引用 ${referenceLimit} 个元素`
        : "",
    );
    return true;
  };
  const locateReference = async (reference: Reference) => {
    const result = await bridge
      .locateAmadeusReference(reference)
      .catch(() => "failed" as const);
    setError(
      result === "found"
        ? ""
        : result === "wrong-project"
          ? "请先打开引用的来源项目"
          : result === "missing"
            ? "找不到这个元素，可能已经删除或移动"
            : "暂时无法定位这个元素，请检查来源项目后重试",
    );
  };
  const openReference = (reference: Reference) => {
    if (reference.target) void locateReference(reference);
    else setPreviewReference(reference);
  };
  const conversationId = detail?.conversation.id;
  const { composerStatus, thinking } = composerPresentation(
    controller,
    display,
  );
  const inspectorOpen =
    !!conversationId &&
    inspectorConversation === conversationId &&
    !filePreview;
  return (
    <div ref={frame} className="amadeus-window">
      <AssistantWindowHeader
        Avatar={Avatar}
        appearance={appearance}
        standalone={standalone}
        splitLayout={splitLayout}
        controller={controller}
        hasExecution={hasExecution}
        inspectorOpen={inspectorOpen}
        stageOpen={stageOpen}
        railOpen={railOpen}
        setInspectorConversation={setInspectorConversation}
        setStageOpen={setStageOpen}
        setRailOpen={setRailOpen}
      />
      {appearance.notice && (
        <div className="amadeus-running-banner" role="status">
          {appearance.notice}
        </div>
      )}
      {activeRun && detail?.conversation.id !== activeRun.conversation_id && (
        <div className="amadeus-running-banner">
          <span>Amadeus 正在另一个对话中处理任务</span>
          <button onClick={() => void open(activeRun.conversation_id)}>
            返回运行中的对话
          </button>
        </div>
      )}
      <div className="amadeus-body">
        <AssistantWindowHistory
          controller={controller}
          railOpen={railOpen}
          setRailOpen={setRailOpen}
          workshopImage={workshopImage}
        />
        <main className="amadeus-chat" data-popover-boundary>
          {detail?.conversation.observation_only && (
            <div className="amadeus-running-banner" role="status">
              迁入历史仅供核对，原任务状态与结果未知记录继续保留。
              <button className="btn" onClick={() => void startFromHistory()}>
                带入历史，新建对话
              </button>
            </div>
          )}
          {detail?.conversation.executor_kind === "legacy-pi" && (
            <div className="amadeus-running-banner">
              旧内核历史只读。新对话使用 Code Agent。
              <button className="btn" onClick={() => void startFromHistory()}>
                带入历史，新建对话
              </button>
            </div>
          )}

          <AssistantWindowFiles
            controller={controller}
            localBrowser={localBrowser}
            openFolder={openFolder}
          />
          <TranscriptViewport key={detail?.conversation.id}>
            {!detail?.messages.length && (
              <div className="amadeus-welcome">
                <div className="amadeus-welcome-avatar">
                  <Avatar
                    state={avatarState}
                    sourceUrl={appearance.url}
                    camera="avatar"
                  />
                </div>
                <h1>你好，我是 Amadeus</h1>
                <p>
                  可以读取当前应用、解释选中的控件，或帮助你完成跨应用工作。
                </p>
                <div className="amadeus-suggestions">
                  <button onClick={() => setDraft("帮我看看当前窗口里的项目")}>
                    看看当前窗口里的项目
                  </button>
                  <button
                    onClick={() => {
                      if (attachSelection()) setDraft("解释一下我选中的对象");
                    }}
                  >
                    解释选中的对象
                  </button>
                  <button onClick={() => setDraft("列出当前可用的工具能力")}>
                    列出可用能力
                  </button>
                </div>
              </div>
            )}
            {detail && (
              <ActivityFeed
                detail={presentedDetail!}
                owner={owner}
                runs={runs}
                display={display || undefined}
                messageActions={messageActions}
                onRestoreInstruction={(item) => {
                  if (
                    new Set(
                      [...references, ...item.references].map(referenceKey),
                    ).size > referenceLimit
                  ) {
                    setError(
                      `恢复后将超过 ${referenceLimit} 项引用，请先移除部分草稿引用。`,
                    );
                    return;
                  }
                  setDraft((previous) =>
                    [previous, item.text].filter(Boolean).join("\n\n"),
                  );
                  setReferences((previous) =>
                    mergeReferences(previous, item.references),
                  );
                }}
                onReference={openReference}
                onApproval={decideApproval}
                onReviseApproval={reviseApproval}
                onReviseArtifact={reviseArtifact}
                onAnswer={answerQuestion}
                onContinue={continueRun}
                selectedTool={inspectorOpen ? selectedTool : null}
                onInspect={(key) => {
                  setSelectedTool(key);
                  closeFilePreview();
                  setStageOpen(false);
                  setInspectorConversation(conversationId);
                }}
              />
            )}
            {actionViews.map((execution) => (
              <ActionExecution
                key={execution.actionId}
                execution={execution}
                onCancel={controller.cancelApproval}
              />
            ))}
            <div className="amadeus-thinking-status" role="status">
              {thinking ? "正在思考…" : null}
            </div>
          </TranscriptViewport>
          <AssistantWindowComposer
            controller={controller}
            ProjectPicker={ProjectPicker}
            owner={owner}
            writable={conversationWritable}
            standalone={standalone}
            composerStatus={composerStatus}
            messageActions={messageActions}
            openReference={openReference}
            attachSelection={attachSelection}
          />
        </main>
        {filePreview && (
          <FileInspector file={filePreview} onClose={closeFilePreview} />
        )}
        {hasExecution && inspectorOpen && (
          <ExecutionInspector
            tools={display!.tools}
            selected={selectedTool}
            onSelect={setSelectedTool}
            onClose={() => setInspectorConversation(undefined)}
          />
        )}
        {stageOpen && !filePreview && (
          <aside className="amadeus-stage" aria-label="红莉栖数字人舞台">
            <div className="amadeus-stage-head">
              <strong>{appearance.name}</strong>
              <small>{avatarStateLabels[avatarState]}</small>
            </div>
            <div className="amadeus-stage-art">
              <Avatar
                state={avatarState}
                sourceUrl={appearance.url}
                camera="stage"
              />
            </div>
          </aside>
        )}
      </div>
      <ConfirmDialog
        open={deleteItem !== null}
        title={`删除「${deleteItem?.title ?? ""}」？`}
        description={
          <>
            <p>这会同时删除本地消息与会话文件，删除后无法恢复。</p>
            {error && <p role="alert">{error}</p>}
          </>
        }
        confirmLabel="删除"
        pending={deleting}
        confirmDisabled={busy}
        onCancel={() => setDeleteItem(null)}
        onConfirm={async () => {
          if (!deleteItem || deleting || busy) return;
          setDeleting(true);
          setError("");
          try {
            await remove(deleteItem);
          } catch (cause) {
            setError(cause instanceof Error ? cause.message : String(cause));
          } finally {
            setDeleting(false);
          }
        }}
      />
      <AssistantWindowReference
        previewReference={previewReference}
        setPreviewReference={setPreviewReference}
        locateReference={locateReference}
      />
      {capabilitiesOpen && (
        <CapabilityDialog
          selected={loaded}
          toolApis={toolApis}
          mcpServers={mcpServers}
          skills={skills}
          scriptAvailable={scriptAvailable}
          registeredOperations={registeredOperations}
          onClose={() => setCapabilitiesOpen(false)}
          onApply={(next) => {
            setLoaded(next);
            setCapabilitiesOpen(false);
          }}
        />
      )}
    </div>
  );
}
