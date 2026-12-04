import { useRef, useState, type RefObject } from "react";
import type { DisplayItem } from "../model/displayTimeline";
import type { ChatMessage, Detail } from "../model/protocol";

const isSavedText = (message: ChatMessage) =>
  message.role === "user" || message.role === "assistant";

export function messageAnchors(
  messages: ChatMessage[],
  entries: DisplayItem[],
) {
  const saved = new Map(
    messages.filter(isSavedText).map((item) => [item.id, item]),
  );
  const exact = new Set(
    entries.flatMap((item) =>
      item.kind === "message" ? [item.message.id] : [],
    ),
  );
  const byRun = new Map<string, ChatMessage[]>();
  for (const message of saved.values()) {
    if (
      message.role !== "assistant" ||
      !message.run_id ||
      exact.has(message.id)
    )
      continue;
    const siblings = byRun.get(message.run_id) ?? [];
    siblings.push(message);
    byRun.set(message.run_id, siblings);
  }
  const anchors = new Map<string, ChatMessage>();
  for (const item of [...entries].reverse()) {
    if (item.kind !== "message" || item.streaming) continue;
    const { message } = item;
    const stored = saved.get(message.id);
    if (stored) anchors.set(message.id, stored);
    else if (message.role === "assistant" && message.run_id) {
      const candidates = byRun.get(message.run_id);
      if (candidates?.length === 1) {
        anchors.set(message.id, candidates[0]);
        byRun.delete(message.run_id);
      }
    }
  }
  return anchors;
}

type ForkTarget = { messageId: string; requestId: string };
type Interaction = {
  scope?: object;
  conversationId?: string;
  ids: string[];
  fork?: ForkTarget;
};

export function useMessageActions({
  scopeKey,
  detail,
  busy,
  writable,
  frame,
  onPin,
  onFork,
}: {
  scopeKey?: string;
  detail: Detail | null;
  busy: boolean;
  writable: boolean;
  frame: RefObject<HTMLElement | null>;
  onPin: (
    conversationId: string,
    messageId: string,
    pinned: boolean,
  ) => Promise<void>;
  onFork: (
    conversationId: string,
    messageId: string,
    requestId: string,
  ) => Promise<void>;
}) {
  const conversationId = detail?.conversation.id;
  const identity = JSON.stringify([scopeKey, conversationId]);
  const scope = useRef({ identity });
  if (scope.current.identity !== identity) scope.current = { identity };
  const currentScope = scope.current;
  const [interaction, setInteraction] = useState<Interaction>({ ids: [] });
  const [pinOperation, setPinOperation] = useState<{
    scope: object;
    messageId: string;
  }>();
  const pendingPin =
    pinOperation?.scope === currentScope ? pinOperation.messageId : undefined;
  const [pendingForkOperation, setPendingForkOperation] = useState<object>();
  const forkOperation = useRef<{ scope: object; request: object } | undefined>(
    undefined,
  );
  const pendingFork =
    forkOperation.current?.scope === currentScope && !!pendingForkOperation;
  const [feedback, setFeedback] = useState<{
    conversationId?: string;
    text: string;
    error?: boolean;
  }>();
  if (interaction.scope !== currentScope)
    setInteraction({ scope: currentScope, conversationId, ids: [] });
  const current =
    interaction.scope === currentScope ? interaction : { ids: [] };
  const messages = detail?.messages.filter(isSavedText) ?? [];
  const selected = messages.filter((message) =>
    current.ids.includes(message.id),
  );
  const report = (text: string, error = false) => {
    if (scope.current === currentScope)
      setFeedback({ conversationId, text, error });
  };
  const select = (ids: string[]) =>
    setInteraction({ scope: currentScope, conversationId, ids });
  const copy = async (items: ChatMessage[]) => {
    try {
      await navigator.clipboard.writeText(
        items.map(({ content }) => content).join("\n\n"),
      );
      report(
        items.length === 1 ? "已复制消息" : `已复制 ${items.length} 条消息`,
      );
    } catch {
      report("无法访问剪贴板，请手动复制消息正文。", true);
    }
  };
  return {
    canPin: writable && detail?.conversation.executor_kind !== "legacy-pi",
    canFork: writable,
    busy,
    pendingPin,
    pendingFork,
    selected,
    messages,
    feedback:
      feedback?.conversationId === conversationId ? feedback : undefined,
    fork: current.fork,
    select,
    copy,
    toggle: (messageId: string) => {
      const ids = current.ids;
      select(
        ids.includes(messageId)
          ? ids.filter((id) => id !== messageId)
          : [...ids, messageId],
      );
    },
    jump: (messageId: string) => {
      requestAnimationFrame(() => {
        if (scope.current !== currentScope) return;
        const row = frame.current?.querySelector<HTMLElement>(
          `[data-amadeus-message-id="${CSS.escape(messageId)}"]`,
        );
        row?.scrollIntoView({ block: "center" });
        row?.focus({ preventScroll: true });
      });
    },
    pin: async (message: ChatMessage) => {
      if (!conversationId || pendingPin) return;
      const operation = { scope: currentScope, messageId: message.id };
      setPinOperation(operation);
      try {
        await onPin(conversationId, message.id, !message.pinned);
        report(message.pinned ? "已取消置顶" : "已置顶消息");
      } catch (cause) {
        report(cause instanceof Error ? cause.message : String(cause), true);
      } finally {
        setPinOperation((current) =>
          current === operation ? undefined : current,
        );
      }
    },
    askFork: (messageId: string) => {
      setFeedback(undefined);
      setInteraction({
        ...current,
        scope: currentScope,
        conversationId,
        fork: { messageId, requestId: crypto.randomUUID() },
      });
    },
    cancelFork: () =>
      setInteraction({
        ...current,
        scope: currentScope,
        conversationId,
        fork: undefined,
      }),
    confirmFork: async () => {
      if (
        !conversationId ||
        !current.fork ||
        busy ||
        forkOperation.current?.scope === currentScope
      )
        return;
      const target = current.fork,
        request = {};
      forkOperation.current = { scope: currentScope, request };
      setPendingForkOperation(request);
      try {
        await onFork(
          conversationId,
          current.fork.messageId,
          current.fork.requestId,
        );
        if (scope.current === currentScope)
          setInteraction((value) =>
            value.conversationId === conversationId &&
            value.fork?.requestId === target.requestId
              ? { scope: currentScope, conversationId, ids: [] }
              : value,
          );
      } catch (cause) {
        report(cause instanceof Error ? cause.message : String(cause), true);
      } finally {
        if (forkOperation.current?.request === request)
          forkOperation.current = undefined;
        setPendingForkOperation((value) =>
          value === request ? undefined : value,
        );
      }
    },
  };
}

export type MessageActions = ReturnType<typeof useMessageActions>;
