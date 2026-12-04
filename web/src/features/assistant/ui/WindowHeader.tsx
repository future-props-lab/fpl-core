import {
  History,
  Plus,
  X,
  ScrollText,
  UserRound,
  ArrowLeft,
  PanelRight,
  AppWindow,
  ExternalLink,
} from "lucide-react";
import { LoadingState } from "../../../shared/ui/LoadingState";
import type { Dispatch, SetStateAction } from "react";
import type {
  AssistantWindowProps,
  AssistantWindowController,
} from "./windowPorts";
import { avatarStateLabels } from "./windowPresentation";
type Props = Pick<
  AssistantWindowProps,
  "Avatar" | "appearance" | "standalone" | "splitLayout"
> & {
  controller: Pick<
    AssistantWindowController,
    | "detail"
    | "avatarState"
    | "busy"
    | "saving"
    | "create"
    | "bridge"
    | "closeFilePreview"
    | "setHistoryOpen"
  >;
  hasExecution: boolean;
  inspectorOpen: boolean;
  stageOpen: boolean;
  railOpen: boolean;
  setInspectorConversation: Dispatch<SetStateAction<string | undefined>>;
  setStageOpen: Dispatch<SetStateAction<boolean>>;
  setRailOpen: Dispatch<SetStateAction<boolean>>;
};
export function AssistantWindowHeader({
  Avatar,
  appearance,
  standalone,
  splitLayout,
  controller,
  hasExecution,
  inspectorOpen,
  stageOpen,
  railOpen,
  setInspectorConversation,
  setStageOpen,
  setRailOpen,
}: Props) {
  const {
    detail,
    avatarState,
    busy,
    saving,
    create,
    bridge,
    closeFilePreview,
    setHistoryOpen,
  } = controller;
  const conversationId = detail?.conversation.id;
  return (
    <header className="amadeus-header">
      <div className="amadeus-brand">
        <Avatar
          state={avatarState}
          sourceUrl={appearance.url}
          camera="avatar"
        />
        <div>
          <strong title={standalone ? detail?.conversation.title : undefined}>
            {(standalone && detail?.conversation.title) || "Amadeus"}
          </strong>
          <small>
            <span
              className={`amadeus-status-dot amadeus-status-${avatarState}`}
            />
            {standalone && detail && "Amadeus · "}
            {busy ? "运行中" : avatarStateLabels[avatarState]}
            {saving ? (
              <>
                {" "}
                · <LoadingState variant="inline" label="正在保存" />
              </>
            ) : (
              !busy && " · 已保存到本机"
            )}
          </small>
        </div>
      </div>
      <div className="amadeus-header-actions">
        {standalone && (
          <a className="amadeus-header-link" href="/">
            <ArrowLeft size={16} aria-hidden />
            返回 Studio
          </a>
        )}
        {hasExecution && (
          <button
            title={inspectorOpen ? "收起执行详情" : "查看执行详情"}
            aria-label={inspectorOpen ? "收起执行详情" : "查看执行详情"}
            aria-pressed={inspectorOpen}
            onClick={() => {
              setInspectorConversation(
                inspectorOpen ? undefined : conversationId,
              );
              if (!inspectorOpen) {
                setStageOpen(false);
                closeFilePreview();
              }
            }}
          >
            <ScrollText size={17} />
          </button>
        )}
        <button
          title={stageOpen ? "折叠数字人" : "展开数字人"}
          aria-label={stageOpen ? "折叠数字人" : "展开数字人"}
          aria-pressed={stageOpen}
          onClick={() => {
            const next = !stageOpen;
            setStageOpen(next);
            if (next) {
              setInspectorConversation(undefined);
              closeFilePreview();
            }
          }}
        >
          <UserRound size={17} />
        </button>
        <button
          title="历史对话"
          aria-label="历史对话"
          aria-pressed={railOpen}
          onClick={() => {
            setRailOpen(!railOpen);
            if (!railOpen) setHistoryOpen(true);
          }}
        >
          <History size={17} />
        </button>
        <button
          title="新建对话"
          aria-label="新建对话"
          onClick={() => void create()}
        >
          <Plus size={18} />
        </button>
        {!standalone && (
          <div
            className="amadeus-window-actions"
            role="group"
            aria-label="窗口显示"
          >
            {splitLayout && (
              <button
                type="button"
                className="amadeus-header-link amadeus-layout-switch"
                title={splitLayout.active ? "切换为右侧弹窗" : "切换为分屏"}
                aria-label={
                  splitLayout.active ? "切换为右侧弹窗" : "切换为分屏"
                }
                onClick={splitLayout.toggle}
              >
                {splitLayout.active ? (
                  <AppWindow size={16} aria-hidden />
                ) : (
                  <PanelRight size={16} aria-hidden />
                )}
                {splitLayout.active ? "弹窗" : "分屏"}
              </button>
            )}
            <a
              className="amadeus-header-link"
              href={
                detail
                  ? `/amadeus?conversation=${encodeURIComponent(detail.conversation.id)}`
                  : "/amadeus"
              }
              title="在新标签页打开 Amadeus"
              aria-label="在新标签页打开 Amadeus"
              target="_blank"
              rel="noopener"
            >
              <ExternalLink size={16} aria-hidden />
              新标签页
            </a>
            <button
              title="关闭 Amadeus"
              aria-label="关闭 Amadeus"
              onClick={() => void bridge.hideAmadeus()}
            >
              <X size={18} />
            </button>
          </div>
        )}
      </div>
    </header>
  );
}
