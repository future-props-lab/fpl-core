import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type {
  Context,
  Conversation,
  Reference,
} from "@fpl/core-ui/assistant-model";
import type {
  AgentSummary,
  AssistantTransport,
  AvatarState,
  CapabilityPorts,
  ConversationBridge,
  ConversationPorts,
} from "./ports";
import { conversationActions } from "./conversationActions";
import {
  conversationInteractions,
  type ApprovalDecision,
} from "./conversationInteractions";
import { useAmadeusCapabilities } from "./useAmadeusCapabilities";
import { useAmadeusData } from "./useAmadeusData";
import { useAmadeusRun } from "./useAmadeusRun";

type Attachments = {
  isImporting: () => boolean;
  importAttachments: (files: File[], busy: () => boolean) => Promise<void>;
};
type ProjectSelection<Project> = {
  useProjectSelection: (input: {
    owner: string;
    conversationId?: string;
    pageContexts: Context[];
    lastRunContexts: Context[];
    standalone: boolean;
  }) => { projects: Project[]; setProjects: (items: Project[]) => void };
  selectedProjectContexts: (
    contexts: Context[],
    projects: Project[],
    owner: string,
  ) => Context[];
};

export type ActionLookup = (id: string) =>
  | {
      conversationId: string;
      actionId: string;
      toolName: string;
    }
  | undefined;

type ApprovalExecution<Controls> = {
  activeActionRef: { current: { actionId: string } | null };
  decide: (decision: ApprovalDecision) => Promise<boolean>;
  controls: (lookup: ActionLookup) => Controls;
};

/** Bind the application's stable ports once, outside React. The window keys the hook by owner. */
export function createAmadeusController<
  Agent extends AgentSummary,
  Bridge extends ConversationBridge,
  Project,
  Groups,
  Files extends Attachments,
  Controls extends object,
>(
  runtime: AssistantTransport & ConversationPorts & CapabilityPorts<Agent>,
  {
    useBridge,
    useApproval,
    useAttachments,
    groupConversations,
    projects: { useProjectSelection, selectedProjectContexts },
  }: {
    useBridge: () => Bridge;
    useApproval: (owner: string, bridge: Bridge) => ApprovalExecution<Controls>;
    useAttachments: (
      owner: string,
      data: ReturnType<typeof useAmadeusData>,
      keepModelSelection: (id: string) => void,
      setError: (message: string) => void,
    ) => Files;
    projects: ProjectSelection<Project>;
    groupConversations: (
      conversations: Conversation[],
      search: string,
      editingId?: string,
    ) => Groups;
  },
) {
  return function useAmadeusController(
    owner: string,
    initialConversationId?: string,
    standalone = false,
  ) {
    const bridge = useBridge();
    const [historyOpen, setHistoryOpen] = useState(true);
    const [search, setSearch] = useState("");
    const [error, setError] = useState("");
    const [renameItem, setRenameItem] = useState<Conversation | null>(null);
    const [renameTitle, setRenameTitle] = useState("");
    const [deleteItem, setDeleteItem] = useState<Conversation | null>(null);
    const [previewReference, setPreviewReference] = useState<Reference | null>(
      null,
    );
    const [avatarState, setAvatarState] = useState<AvatarState>("idle");
    const approval = useApproval(owner, bridge);
    const { activeActionRef } = approval;
    const avatarTimerRef = useRef<number | undefined>(undefined);
    const isExecutingAction = useCallback(
      (id: string) => activeActionRef.current?.actionId === id,
      [activeActionRef],
    );
    const onPickFinished = useCallback(() => {
      setAvatarState((current) => (current === "listening" ? "idle" : current));
    }, []);
    useEffect(() => () => window.clearTimeout(avatarTimerRef.current), [owner]);

    const showAvatarState = useCallback(
      (state: AvatarState, resetAfter?: number) => {
        if (avatarTimerRef.current) window.clearTimeout(avatarTimerRef.current);
        setAvatarState(state);
        if (resetAfter) {
          avatarTimerRef.current = window.setTimeout(() => {
            setAvatarState("idle");
            avatarTimerRef.current = undefined;
          }, resetAfter);
        }
      },
      [],
    );

    const data = useAmadeusData(runtime, {
      owner,
      initialConversationId,
      standalone,
      bridge,
      isExecutingAction,
      onPickFinished,
      onError: setError,
    });
    const {
      conversations,
      detail,
      runs,
      contexts,
      getDetail,
      open,
      refreshList,
      captureSelection,
      updateDetail,
      setDraft,
    } = data;
    const capabilities = useAmadeusCapabilities(
      runtime,
      owner,
      detail?.conversation,
      runs,
      setError,
    );
    const attachments = useAttachments(
      owner,
      data,
      capabilities.keepModelSelection,
      setError,
    );
    const scopedContexts = contexts.filter(
      (item) => item.userId === owner && item.accountId === owner,
    );
    const conversationId = detail?.conversation.id;
    const { projects, setProjects } = useProjectSelection({
      owner,
      conversationId,
      pageContexts: scopedContexts,
      lastRunContexts:
        runs.filter(({ run }) => run.conversation_id === conversationId).at(-1)
          ?.run.context ?? [],
      standalone,
    });

    const { busy, setMode, send, ...run } = useAmadeusRun(runtime, {
      owner,
      conversations: data,
      capabilities,
      resolveContexts: () =>
        selectedProjectContexts(scopedContexts, projects, owner),
      isImporting: attachments.isImporting,
      setError,
      showAvatarState,
    });
    const { create, pinMessage, forkMessage, rename, remove } =
      conversationActions(runtime, {
        getDetail,
        captureSelection,
        busy,
        refreshList,
        open,
        clearSelection: data.clearSelection,
        updateDetail,
        setError,
        setRenameItem,
        setDeleteItem,
      });

    // Ignore event handlers retained by a dialog after an account or conversation change.
    const isCurrent = captureSelection();
    function selected<Args extends unknown[], Value>(
      command: (...args: Args) => Promise<Value>,
    ) {
      return async (...args: Args) => {
        if (isCurrent()) return command(...args);
      };
    }

    const startFromHistory = async () => {
      if (!isCurrent()) return;
      const previous = getDetail();
      const context =
        previous?.messages
          .slice(-8)
          .map(
            (message) => `${message.role}: ${message.content.slice(0, 3000)}`,
          )
          .join("\n\n") || "";
      const id = await create();
      if (!id || getDetail()?.conversation.id !== id) return;
      setDraft(
        `以下是我选择带入的历史参考，请先核对当前项目状态，再根据我的新要求继续。\n\n${context}\n\n新要求：`,
      );
    };

    const actions = conversationInteractions(
      runtime,
      data,
      { busy, setMode, send },
      approval.decide,
      setError,
    );
    const lookup: ActionLookup = (actionId) => {
      if (!isCurrent()) return;
      const detail = getDetail();
      const action = detail?.actions.find((item) => item.id === actionId);
      if (detail && action)
        return {
          conversationId: detail.conversation.id,
          actionId,
          toolName: action.tool_name,
        };
    };

    const groups = useMemo(
      () => groupConversations(conversations, search, renameItem?.id),
      [conversations, search, renameItem?.id],
    );

    return {
      ...capabilities,
      ...attachments,
      ...run,
      bridge,
      detail,
      runs,
      draft: data.draft,
      setDraft,
      references: data.references,
      setReferences: data.setReferences,
      loaded: data.loaded,
      setLoaded: data.setLoaded,
      historyOpen,
      setHistoryOpen,
      search,
      setSearch,
      setMode,
      busy,
      saving: false,
      error,
      setError,
      ...approval.controls(lookup),
      renameItem,
      setRenameItem,
      renameTitle,
      setRenameTitle,
      deleteItem,
      setDeleteItem,
      previewReference,
      setPreviewReference,
      avatarState,
      showAvatarState,
      open: selected(async (id: string) => {
        setError("");
        try {
          return await open(id);
        } catch (cause) {
          // Superseded reads are already discarded by useAmadeusData.
          setError(cause instanceof Error ? cause.message : String(cause));
        }
      }),
      ...actions,
      create: selected(create),
      pinMessage: selected(pinMessage),
      forkMessage: selected(forkMessage),
      rename: selected(rename),
      remove: selected(remove),
      importAttachments: selected((files: File[]) =>
        attachments.importAttachments(files, () => run.submitting),
      ),
      send: selected(send),
      stop: () => {
        if (isCurrent()) run.stop();
      },
      startFromHistory,
      scopedContexts,
      projects,
      setProjects,
      groups,
    };
  };
}
