import { useEffect, useRef, useState } from "react";
import type { useAmadeusData } from "./useAmadeusData";
import type { useAmadeusCapabilities } from "./useAmadeusCapabilities";
import type { AssistantTransport, AvatarState } from "./ports";
import {
  conversationConflict,
  CONVERSATION_CONFLICT_MESSAGE,
} from "./revisionConflict";
import type {
  Context,
  Conversation,
  Detail,
  Run,
  RunDetail,
  RunInstruction,
} from "@fpl/core-ui/assistant-model";

export function useAmadeusRun({ fetchApiJson, apiError }: Pick<AssistantTransport, "fetchApiJson" | "apiError">, {
  owner,
  conversations,
  capabilities,
  resolveContexts,
  isImporting,
  setError,
  showAvatarState,
}: {
  owner: string;
  conversations: Pick<
    ReturnType<typeof useAmadeusData>,
    | "getDetail"
    | "open"
    | "openRecoveredRun"
    | "refreshList"
    | "acceptRun"
    | "updateDetail"
    | "draft"
    | "references"
    | "loaded"
    | "captureSelection"
    | "selectionPending"
    | "adopt"
    | "clearDraft"
  >;
  capabilities: Pick<
    ReturnType<typeof useAmadeusCapabilities>,
    | "agents"
    | "agentId"
    | "modelId"
    | "modelVariant"
    | "modelVariants"
    | "harnessEffort"
    | "harnessEfforts"
    | "harnessCatalogStatus"
    | "fast"
    | "codexImageGeneration"
    | "fastAvailable"
    | "setFast"
    | "reasoningEffort"
    | "keepModelSelection"
  >;
  resolveContexts: () => Context[];
  isImporting: () => boolean;
  setError: (message: string) => void;
  showAvatarState: (state: AvatarState, resetAfter?: number) => void;
}) {
  const [mode, setMode] = useState<"agent" | "plan">("agent");
  const [activeRun, setActiveRun] = useState<Run | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [inserting, setInserting] = useState(false);
  const [canInsert, setCanInsert] = useState(false);
  const [stopping, setStopping] = useState(false);
  const stoppingRef = useRef(false);
  const insertingRef = useRef(false);
  const insertionAttempt = useRef<{ signature: string; id: string } | null>(
    null,
  );
  const submittingRef = useRef(false);
  const submissionVersion = useRef(0);
  const lifetime = useRef<AbortController | undefined>(undefined);
  const activeRunRef = useRef<Run | null>(null);
  const busy = submitting || activeRun !== null;
  const isBusy = () => submittingRef.current || activeRunRef.current !== null;
  const {
    getDetail,
    open,
    openRecoveredRun,
    refreshList,
    acceptRun,
    updateDetail,
    draft,
    references,
    loaded,
    captureSelection,
    selectionPending,
    adopt,
    clearDraft,
  } = conversations;
  const {
    agents,
    agentId,
    modelId,
    modelVariant,
    modelVariants,
    harnessEffort,
    harnessEfforts,
    harnessCatalogStatus,
    fast,
    codexImageGeneration,
    fastAvailable,
    setFast,
    reasoningEffort,
    keepModelSelection,
  } = capabilities;

  useEffect(() => {
    const request = new AbortController();
    lifetime.current = request;
    activeRunRef.current = null;
    setActiveRun(null);
    submittingRef.current = false;
    setSubmitting(false);
    setInserting(false);
    setStopping(false);
    stoppingRef.current = false;
    insertingRef.current = false;
    insertionAttempt.current = null;
    setCanInsert(false);
    const isCurrent = captureSelection();
    const version = submissionVersion.current;
    void fetchApiJson<RunDetail | null>("/v1/amadeus/runs/active", {
      signal: request.signal,
    })
      .then(async (running) => {
        if (
          request.signal.aborted ||
          !running ||
          version !== submissionVersion.current
        )
          return;
        activeRunRef.current = running.run;
        setActiveRun(running.run);
        setCanInsert(running.can_receive === true);
        await openRecoveredRun(running.run.conversation_id, isCurrent);
      })
      .catch((cause) => {
        if (!request.signal.aborted) setError(String(cause));
      });
    return () => request.abort();
  }, [owner, captureSelection, openRecoveredRun, setError, fetchApiJson]);

  const stop = () => {
    const run = activeRunRef.current;
    if (!run || stoppingRef.current) return;
    stoppingRef.current = true;
    setStopping(true);
    setCanInsert(false);
    const scope = lifetime.current;
    void fetchApiJson(
      `/v1/amadeus/conversations/${run.conversation_id}/runs/${run.id}/cancel`,
      { method: "POST" },
    ).catch((cause) => {
      if (!scope?.signal.aborted) {
        stoppingRef.current = false;
        setStopping(false);
        setError(String(cause));
      }
    });
  };

  useEffect(() => {
    // On an owner change the recovery effect clears the ref before React
    // commits the state update. Do not poll the old run with the new session.
    if (!activeRun || activeRunRef.current !== activeRun) return;
    const request = new AbortController();
    let timer: number | undefined;
    const run = activeRun;
    const poll = async () => {
      try {
        const value = await fetchApiJson<RunDetail>(
          `/v1/amadeus/conversations/${run.conversation_id}/runs/${run.id}`,
          { signal: request.signal },
        );
        if (request.signal.aborted) return;
        acceptRun(value);
        setCanInsert(value.can_receive === true && !stoppingRef.current);
        const selected = getDetail();
        if (
          selected?.conversation.id === run.conversation_id &&
          value.instructions?.some(
            (item) =>
              !selected.messages.some(
                (message) => message.id === item.message_id,
              ),
          )
        ) {
          const isCurrent = captureSelection();
          const detail = await fetchApiJson<Detail>(
            `/v1/amadeus/conversations/${run.conversation_id}`,
            { signal: request.signal },
          );
          if (!request.signal.aborted)
            updateDetail(isCurrent, (current) =>
              detail.conversation.revision >= current.conversation.revision
                ? detail
                : current,
            );
        }
        if (!["running", "cancelling"].includes(value.run.status)) {
          setActiveRun(null);
          activeRunRef.current = null;
          stoppingRef.current = false;
          setStopping(false);
          showAvatarState(
            value.run.status === "completed" ? "success" : "paused",
            2200,
          );
          if (value.run.error_message) setError(value.run.error_message);
          if (getDetail()?.conversation.id === run.conversation_id)
            await open(run.conversation_id);
          await refreshList();
          return;
        }
      } catch (cause) {
        if (!request.signal.aborted)
          setError(`连接暂时中断，正在重新读取任务状态：${String(cause)}`);
      }
      if (!request.signal.aborted)
        timer = window.setTimeout(() => void poll(), 1200);
    };
    void poll();
    return () => {
      request.abort();
      if (timer) window.clearTimeout(timer);
    };
  }, [
    activeRun,
    fetchApiJson,
    acceptRun,
    captureSelection,
    updateDetail,
    getDetail,
    open,
    refreshList,
    setError,
    showAvatarState,
  ]);

  const send = async (options?: {
    prompt: string;
    sourceRunId: string;
    mode: "agent" | "plan";
    feedback?: string;
  }) => {
    const prompt =
      options?.prompt ||
      draft.trim() ||
      (references.length && !activeRunRef.current
        ? "请查看我引用的内容。"
        : "");
    if ((!prompt && !references.length) || isImporting() || selectionPending())
      return;
    const running = activeRunRef.current;
    if (running && !options) {
      const current = getDetail();
      if (
        stoppingRef.current ||
        !canInsert ||
        insertingRef.current ||
        current?.conversation.id !== running.conversation_id
      )
        return;
      insertingRef.current = true;
      setInserting(true);
      const isCurrent = captureSelection();
      const scope = lifetime.current;
      const refs = references.map(({ windowId, ...item }) => ({
        ...item,
        window_id: windowId,
      }));
      const signature = JSON.stringify([running.id, prompt, refs]);
      if (insertionAttempt.current?.signature !== signature)
        insertionAttempt.current = { signature, id: crypto.randomUUID() };
      setError("");
      try {
        await fetchApiJson<RunInstruction>(
          `/v1/amadeus/conversations/${running.conversation_id}/runs/${running.id}/instructions`,
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              request_id: insertionAttempt.current.id,
              expected_revision: current.conversation.revision,
              text: prompt,
              references: refs,
            }),
          },
        );
        if (scope?.signal.aborted) return;
        insertionAttempt.current = null;
        clearDraft(isCurrent, { text: draft, references });
        setCanInsert(false);
        const snapshot = await fetchApiJson<Detail>(
          `/v1/amadeus/conversations/${running.conversation_id}`,
        );
        if (!scope?.signal.aborted)
          updateDetail(isCurrent, (current) =>
            snapshot.conversation.revision >= current.conversation.revision
              ? snapshot
              : current,
          );
      } catch (cause) {
        if (!scope?.signal.aborted)
          setError(
            conversationConflict(apiError(cause))
              ? CONVERSATION_CONFLICT_MESSAGE
              : `补充消息未确认，请查看消息状态；输入已保留：${String(cause)}`,
          );
      } finally {
        if (!scope?.signal.aborted) {
          insertingRef.current = false;
          setInserting(false);
        }
      }
      return;
    }
    if (isBusy()) return;
    if (!agents.find((a) => a.id === agentId)?.available) {
      setError("请先在 AI 能力 → 模型与智能体 → 编程智能体 配置并授权此 Agent");
      return;
    }
    if (
      (modelVariant &&
        !modelVariants.some((option) => option.id === modelVariant)) ||
      (harnessEffort &&
        !harnessEfforts.some((option) => option.id === harnessEffort)) ||
      (fast && !fastAvailable)
    ) {
      setError(
        harnessEffort && harnessCatalogStatus === "loading"
          ? "正在读取所选模型的推理档位，请稍后再试"
          : "上次选择的运行选项当前不可用，请重新选择或使用 CLI 默认选项",
      );
      return;
    }
    if (getDetail()?.conversation.executor_kind === "legacy-pi") {
      setError("旧对话只读；请复制需要的上下文并新建 Code Agent 对话");
      return;
    }
    submittingRef.current = true;
    submissionVersion.current++;
    const requestScope = lifetime.current;
    setSubmitting(true);
    const isCurrent = captureSelection();
    setError("");
    showAvatarState("thinking");
    try {
      let current = getDetail();
      if (
        current?.conversation.agent_id &&
        current.conversation.agent_id !== agentId
      ) {
        setError("切换 Agent 请先新建对话");
        return;
      }
      if (!current) {
        const created = await fetchApiJson<Conversation>(
          "/v1/amadeus/conversations",
          { method: "POST" },
        );
        if (!isCurrent()) return;
        // A first send already has a local model selection. History restoration
        // applies when opening a saved conversation, not when allocating its ID.
        keepModelSelection(created.id);
        current = {
          conversation: created,
          messages: [],
          actions: [],
          questions: [],
        };
        adopt(current);
      }
      const isSubmittingToSelection = captureSelection();
      const refs = options
        ? []
        : references.map(({ windowId, ...item }) => ({
            ...item,
            window_id: windowId,
          }));
      if (!options || options.feedback) {
        const snapshot = await fetchApiJson<Detail>(
          `/v1/amadeus/conversations/${current.conversation.id}/messages`,
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              expected_revision: current.conversation.revision,
              role: "user",
              content: options?.feedback || prompt,
              references: refs,
            }),
          },
        );
        updateDetail(isSubmittingToSelection, () => snapshot);
        current = snapshot;
      }
      // A saved message is not a run receipt. Do not start work on a
      // conversation the user left while waiting for that message.
      if (requestScope?.signal.aborted || !isSubmittingToSelection()) return;
      const value = await fetchApiJson<RunDetail>(
        `/v1/amadeus/conversations/${current.conversation.id}/runs`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            agent_id: agentId,
            agent_model: modelId === "default" ? "" : modelId,
            reasoning_effort: reasoningEffort || undefined,
            model_variant: modelVariant || undefined,
            harness_effort: harnessEffort || undefined,
            service_tier: fast ? "fast" : undefined,
            codex_image_generation:
              agentId === "codex" ? codexImageGeneration : undefined,
            mode: options?.mode || mode,
            source_run_id: options?.sourceRunId,
            context: resolveContexts().map((context) => {
              const visibleContext = { ...context };
              delete visibleContext.selection;
              return visibleContext;
            }),
            references: refs,
            capabilities: loaded,
          }),
        },
      );
      if (requestScope?.signal.aborted) return;
      if (fast) setFast(false);
      setActiveRun(value.run);
      activeRunRef.current = value.run;
      if (isSubmittingToSelection()) acceptRun(value);
      if (!options)
        clearDraft(isSubmittingToSelection, { text: draft, references });
      await refreshList();
    } catch (cause) {
      const conflict = conversationConflict(apiError(cause));
      if (!requestScope?.signal.aborted) {
        setError(conflict ? CONVERSATION_CONFLICT_MESSAGE : String(cause));
        showAvatarState("error", 3200);
      }
      if (options?.feedback) throw cause;
    } finally {
      if (!requestScope?.signal.aborted) {
        submittingRef.current = false;
        setSubmitting(false);
      }
    }
  };

  return {
    mode,
    setMode,
    activeRun,
    busy,
    isBusy,
    send,
    stop,
    inserting,
    stopping,
    canInsert,
    submitting,
  };
}
