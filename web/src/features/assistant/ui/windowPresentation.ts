import type { AssistantWindowController } from "./windowPorts";
import type { buildDisplayTimeline } from "../model/displayTimeline";
export const avatarStateLabels = {
  idle: "待命",
  listening: "聆听中",
  thinking: "思考中",
  tool: "执行中",
  success: "已完成",
  error: "需要关注",
  paused: "已暂停",
};
export function composerPresentation(
  controller: Pick<
    AssistantWindowController,
    "activeRun" | "runs" | "busy" | "stopping" | "inserting" | "detail"
  >,
  display: ReturnType<typeof buildDisplayTimeline> | null,
) {
  const { activeRun, runs, busy } = controller;
  const conversationId = controller.detail?.conversation.id;
  const activeSnapshot =
    activeRun && runs.find((entry) => entry.run.id === activeRun.id);
  const activeStatus = activeSnapshot?.run.status ?? activeRun?.status;
  let composerStatus = "";
  let thinking = false;
  if (busy && (!activeRun || activeRun.conversation_id === conversationId)) {
    if (controller.stopping || activeStatus === "cancelling")
      composerStatus = "正在停止…";
    else if (controller.inserting) composerStatus = "正在插入补充消息…";
    else if (!activeStatus || activeStatus === "running") {
      if (
        activeRun &&
        display?.entries.some(
          (entry) =>
            entry.kind === "message" &&
            entry.streaming &&
            entry.message.run_id === activeRun.id,
        )
      )
        composerStatus = "正在输出…";
      else if (
        activeRun &&
        display?.tools.some(
          (tool) =>
            tool.runId === activeRun.id && tool.displayStatus === "running",
        )
      )
        composerStatus = "正在执行工具…";
      else {
        const answered = activeSnapshot?.events.reduce((hasReply, event) => {
          if (
            event.kind === "assistant_message" &&
            typeof event.payload.text === "string" &&
            event.payload.text.trim()
          )
            return true;
          if (event.kind === "tool_call" || event.kind === "reasoning_summary")
            return false;
          return hasReply;
        }, false);
        thinking = !answered;
      }
    }
  }
  return { composerStatus, thinking };
}
