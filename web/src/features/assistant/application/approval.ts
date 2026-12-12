import type { Approval, Context, Detail } from "../model/protocol";

export type ActionExecutionScope = {
  conversationId: string;
  actionId: string;
  toolName: string;
};
export type ActionExecutionState = ActionExecutionScope & {
  status: string;
  output: string;
  cancelling: boolean;
  cancelError?: string;
};
export type AssistantActionOutcome = {
  id: string;
  status: string;
  result?: Record<string, unknown>;
};
/** Semantic account-bound operations; browser cookies and HTTP stay in adapters. */
export type ApprovalTransport = {
  readDetail: (conversationId: string, signal?: AbortSignal) => Promise<Detail>;
  decide: (
    scope: ActionExecutionScope,
    sha256: string,
    allow: boolean,
  ) => Promise<unknown>;
  execute: (scope: ActionExecutionScope) => Promise<AssistantActionOutcome>;
  executeScript: (
    scope: ActionExecutionScope,
    onOutput: (text: string) => void,
  ) => Promise<AssistantActionOutcome>;
  cancel: (scope: ActionExecutionScope) => Promise<AssistantActionOutcome>;
};
export type ActionExecutionPort = {
  activeActionRef: {
    current: { conversationId: string; actionId: string } | null;
  };
  start: (scope: ActionExecutionScope) => void;
  append: (scope: ActionExecutionScope, text: string) => void;
  settle: (
    scope: ActionExecutionScope,
    status: string,
    output?: string,
  ) => void;
};
export type ApprovalOptions = {
  allow: boolean;
  current: Approval | null;
  contexts: Context[];
  owner: string;
  bridge: {
    publishAmadeusMutation: (target: {
      resource: string;
      projectId?: string;
      elementId?: string;
    }) => Promise<unknown>;
  };
  isCurrent: () => boolean;
  signal: AbortSignal;
  acceptDetail: (detail: Detail) => void;
  execution: ActionExecutionPort;
  setError: (message: string) => void;
  transport: ApprovalTransport;
};

export function approvalTarget(
  action: Pick<Approval, "tool_name" | "arguments">,
) {
  const pathParams = action.arguments.path_params;
  const path =
    pathParams && typeof pathParams === "object"
      ? (pathParams as Record<string, unknown>)
      : {};
  const projectId =
    path.project_id ?? path.room_id ?? action.arguments.project_id;
  const elementId = typeof path.note_id === "string" ? path.note_id : undefined;
  const resource =
    action.tool_name === "video_timeline_batch"
      ? "video"
      : /^fpl_operation:([a-z_]+)\./.exec(action.tool_name)?.[1];
  return resource
    ? {
        resource,
        projectId:
          typeof projectId === "string" && projectId ? projectId : undefined,
        elementId,
      }
    : undefined;
}

export async function decideAssistantApproval({
  allow,
  current,
  contexts,
  owner,
  bridge,
  isCurrent,
  signal,
  acceptDetail,
  execution,
  setError,
  transport,
}: ApprovalOptions) {
  const observing = () => !signal.aborted && isCurrent();
  if (
    !current ||
    execution.activeActionRef.current ||
    !observing() ||
    (current.status !== "pending" && !(allow && current.status === "approved"))
  )
    return false;
  const conversationId = current.conversationId;
  const target = approvalTarget(current);
  const projectId = target?.projectId;
  if (
    allow &&
    typeof projectId === "string" &&
    contexts.some(
      (item) =>
        item.projectId === projectId &&
        item.unsaved &&
        item.userId === owner &&
        item.accountId === owner,
    )
  ) {
    setError("目标项目有未保存的编辑。请先在原窗口保存，再确认这项操作。");
    return false;
  }
  const report = (message: string) => {
    if (observing()) setError(message);
  };
  const scope = {
    conversationId,
    actionId: current.id,
    toolName: current.tool_name,
  };
  const reconcile = async () => {
    const snapshot = await transport.readDetail(conversationId, signal);
    if (!observing()) return;
    if (snapshot.conversation.id !== conversationId)
      throw new Error("审批回执不属于原对话");
    acceptDetail(snapshot);
    const action = snapshot.actions.find((item) => item.id === current.id);
    if (action)
      execution.settle(
        scope,
        action.status,
        typeof action.result?.output === "string"
          ? action.result.output
          : undefined,
      );
    return action?.status;
  };
  const notifyProject = () => {
    if (target) void bridge.publishAmadeusMutation(target);
  };
  let receipt: string | undefined;
  const active = { conversationId, actionId: current.id };
  execution.activeActionRef.current = active;
  if (allow) execution.start(scope);
  try {
    if (current.status === "pending")
      await transport.decide(scope, current.arguments_sha256, allow);
    // A decision receipt does not submit an effect. A changed account/view
    // leaves that approval available for an explicit later execution; it must
    // not submit using a replacement browser session.
    if (!observing()) {
      if (allow) execution.settle(scope, "approved");
      return false;
    }
    if (!allow) return (await reconcile()) === "rejected";
    const outcome =
      current.tool_name === "run_script"
        ? await transport.executeScript(scope, (text) =>
            execution.append(scope, text),
          )
        : await transport.execute(scope);
    receipt = outcome.status;
    execution.settle(
      scope,
      receipt,
      typeof outcome.result?.output === "string"
        ? outcome.result.output
        : undefined,
    );
    if (receipt === "completed") notifyProject();
    if (!observing()) return false;
    const status = await reconcile();
    if (status === "unknown") {
      report("操作结果待核实；不会自动重试。");
      execution.settle(scope, "unknown");
      return false;
    }
    if (status) execution.settle(scope, status);
    return status === "completed" || status === "failed";
  } catch (cause) {
    try {
      let status: string | undefined;
      for (let attempt = 0; attempt < 6; attempt++) {
        if (!observing()) return false;
        try {
          status = await reconcile();
          if (!observing()) return false;
          if (status !== "running") break;
        } catch (error) {
          if (attempt === 5) throw error;
        }
        if (attempt < 5)
          await new Promise((resolve) => globalThis.setTimeout(resolve, 1200));
      }
      if (status) execution.settle(scope, status);
      if (status === "completed" && allow) {
        if (receipt !== "completed") notifyProject();
        return true;
      }
      if (status === "rejected" && !allow) return true;
      if (status === "failed" && allow) return true;
      if (status === "running" || status === "unknown") {
        report("操作结果待核实；不会自动重试。");
        return false;
      }
    } catch {
      execution.settle(scope, "unknown");
      report("无法读取审批回执；请恢复连接后重新打开对话查看结果。");
      return false;
    }
    execution.settle(scope, "unknown");
    report(cause instanceof Error ? cause.message : String(cause));
    return false;
  } finally {
    if (execution.activeActionRef.current === active)
      execution.activeActionRef.current = null;
  }
}
