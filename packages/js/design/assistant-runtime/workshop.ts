import {
  mergeReferences,
  workshopProjects,
} from "@fpl/core-ui/assistant-model";
import {
  approvalTarget,
  createAssistantApprovalTransport,
  decideAssistantApproval,
  useAssistantActionExecution,
  useConversationAttachments,
} from "@fpl/core-ui/assistant-ui";
import {
  createAmadeusController,
  type ActionLookup,
} from "./createAmadeusController";
import {
  groupConversations,
  type ApplicationBrand,
} from "./conversationGroups";
import type { ApprovalDecision } from "./conversationInteractions";
import type {
  AgentSummary,
  AssistantTransport,
  CapabilityPorts,
  ConversationBridge,
} from "./ports";
import { workshopProjectSelection } from "./workshopProjectSelection";

type Execution = ReturnType<typeof useAssistantActionExecution>;

export function executionControls(execution: Execution, lookup: ActionLookup) {
  return {
    actionExecution: execution.state,
    cancelApproval: async (actionId: string) => {
      const scope = lookup(actionId);
      if (scope) await execution.cancel(scope);
    },
  };
}

/** Text-only hosts do not expose the execution panel or a stop command. */
export function scriptOutputControls(
  { state }: Execution,
  lookup: ActionLookup,
) {
  return {
    scriptOutput:
      state?.toolName === "run_script" &&
      lookup(state.actionId)?.conversationId === state.conversationId
        ? state.output
        : "",
  };
}

/** Bind once, outside React. Authentication, account remounts and branding stay with the app. */
export function createWorkshopAssistant<
  Agent extends AgentSummary,
  Bridge extends ConversationBridge,
  Controls extends object,
>(
  runtime: AssistantTransport & CapabilityPorts<Agent> & { service: string },
  {
    useBridge,
    applications,
    previewMode,
    approvalControls,
  }: {
    useBridge: () => Bridge;
    applications: readonly ApplicationBrand[];
    previewMode: "text" | "media";
    approvalControls: (execution: Execution, lookup: ActionLookup) => Controls;
  },
) {
  const transport = createAssistantApprovalTransport({
    readJson: runtime.fetchApiJson,
    request: runtime.requestApi,
  });
  return createAmadeusController(
    { ...runtime, approvalTarget, mergeReferences },
    {
      useBridge,
      projects: workshopProjectSelection,
      groupConversations: (items, search, editingId) =>
        groupConversations(
          workshopProjects,
          applications,
          items,
          search,
          editingId,
        ),
      useApproval(owner, bridge) {
        const execution = useAssistantActionExecution(owner, transport);
        return {
          activeActionRef: execution.activeActionRef,
          decide: (decision: ApprovalDecision) =>
            decideAssistantApproval({
              ...decision,
              owner,
              bridge,
              execution,
              transport,
            }),
          controls: (lookup: ActionLookup) =>
            approvalControls(execution, lookup),
        };
      },
      useAttachments(owner, conversations, keepModelSelection, setError) {
        return useConversationAttachments({
          owner,
          conversations,
          keepModelSelection,
          setError,
          request: runtime.requestApi,
          previewMode,
        });
      },
    },
  );
}
