import type {
  Approval,
  Context,
  Detail,
  SavedQuestion,
} from "@fpl/core-ui/assistant-model";
import type { AssistantTransport } from "./ports";
import type { useAmadeusData } from "./useAmadeusData";
import type { useAmadeusRun } from "./useAmadeusRun";
import { submitAmadeusAnswer } from "./answerQuestion";

/** The host decides how an approval is executed and how its output is presented. */
export type ApprovalDecision = {
  allow: boolean;
  current: Approval;
  contexts: Context[];
  isCurrent: () => boolean;
  signal: AbortSignal;
  acceptDetail: (detail: Detail) => void;
  setError: (message: string) => void;
};

type Selection = Pick<
  ReturnType<typeof useAmadeusData>,
  | "getDetail"
  | "captureSelection"
  | "selectionSignal"
  | "open"
  | "contexts"
  | "updateDetail"
  | "runs"
>;
type Run = Pick<ReturnType<typeof useAmadeusRun>, "busy" | "setMode" | "send">;

export function conversationInteractions(
  runtime: Pick<AssistantTransport, "fetchApiJson">,
  data: Selection,
  { busy, setMode, send }: Run,
  decide: (decision: ApprovalDecision) => Promise<boolean>,
  setError: (message: string) => void,
) {
  const { getDetail, captureSelection, open, contexts, updateDetail, runs } =
    data;
  // Bind commands to this render's selection, including A → B → A.
  const isCurrent = captureSelection();
  const findApproval = (actionId: string): Approval | undefined => {
    if (!isCurrent()) return;
    const detail = getDetail();
    const saved = detail?.actions.find((item) => item.id === actionId);
    if (!detail || !saved?.run_id) return;
    return {
      id: saved.id,
      tool_name: saved.tool_name,
      arguments: saved.arguments,
      arguments_sha256: saved.arguments_sha256,
      status: saved.status,
      conversationId: detail.conversation.id,
      runId: saved.run_id,
    };
  };
  const applyDecision = (current: Approval, allow: boolean) =>
    decide({
      current,
      allow,
      contexts,
      isCurrent,
      signal: data.selectionSignal(),
      acceptDetail: (snapshot) => updateDetail(isCurrent, () => snapshot),
      setError,
    });

  const continueRun = async (
    sourceRunId: string,
    nextMode: "agent" | "plan",
    prompt: string,
    feedback?: string,
  ) => {
    const id = getDetail()?.conversation.id;
    if (!isCurrent() || !id || busy) return;
    setMode(nextMode);
    const history = await open(id);
    if (!history || !isCurrent() || getDetail()?.conversation.id !== id) return;
    const source = history.find((item) => item.run.id === sourceRunId)?.run;
    const resolvedInteraction =
      source &&
      ["waiting_approval", "waiting_question"].includes(source.status);
    if (
      resolvedInteraction &&
      history.some((item) => item.run.source_run_id === sourceRunId)
    )
      return;
    await send({ sourceRunId, mode: nextMode, prompt, feedback });
  };

  const reviseArtifact = async (
    sourceRunId: string,
    kind: "plan" | "draft",
    content: string,
    note: string,
  ) => {
    const label = kind === "plan" ? "计划" : "草稿";
    const feedback = `请根据我修订的${label}重新思考并交付新版本。\n\n[我的修订]\n${content}\n\n[补充说明]\n${note || "无"}`;
    if (feedback.length > 90_000)
      throw new Error("修订内容过长，请缩短后重试。");
    await continueRun(
      sourceRunId,
      kind === "plan" ? "plan" : "agent",
      feedback,
      feedback,
    );
  };

  const reviseApproval = async (
    actionId: string,
    arguments_: Record<string, unknown>,
    note: string,
  ) => {
    if (!isCurrent()) return;
    const current = findApproval(actionId);
    if (!current || current.status !== "pending" || busy)
      throw new Error("这份审批已不可修订，请刷新对话。");
    const feedback = `旧提案已撤回。请重新读取目标及最新版本，参考我修订的完整参数重新拟案；不要直接执行。\n\n[参数草案]\n${JSON.stringify(arguments_, null, 2)}\n\n[补充说明]\n${note || "无"}`;
    if (feedback.length > 90_000)
      throw new Error("修订参数过长，请缩短后重试。");
    const withdrawn = await applyDecision(current, false);
    if (!isCurrent()) return;
    if (!withdrawn) throw new Error("撤回旧审批失败");
    await continueRun(current.runId, "agent", feedback, feedback);
  };

  const decideApproval = async (actionId: string, allow: boolean) => {
    const current = findApproval(actionId);
    if (!current) return;
    const handled = await applyDecision(current, allow);
    if (handled && isCurrent())
      await continueRun(
        current.runId,
        "agent",
        allow
          ? "根据刚才已批准的工具结果继续，先核对当前项目状态。"
          : "刚才的操作被拒绝。继续说明可行的下一步，不再执行该操作。",
      );
  };

  const answerQuestion = async (
    question: SavedQuestion,
    answer: string,
    note: string,
  ) => {
    const id = getDetail()?.conversation.id;
    if (!isCurrent() || !id || busy) return;
    await submitAmadeusAnswer(runtime, id, question, answer, note);
    if (!isCurrent()) return;
    await continueRun(
      question.run_id,
      runs.find((item) => item.run.id === question.run_id)?.run.mode || "agent",
      "用户已经回答提问。根据已保存的答案继续。",
    );
  };

  return {
    continueRun,
    reviseArtifact,
    reviseApproval,
    decideApproval,
    answerQuestion,
  };
}
