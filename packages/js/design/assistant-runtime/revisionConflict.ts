import type { AssistantTransport } from "./ports";
import type { Conversation } from "@fpl/core-ui/assistant-model";

export function conversationConflict(error: ReturnType<AssistantTransport["apiError"]>): Conversation | null {
  if (
    !error ||
    error.status !== 409 ||
    error.problem.code !== "revision_conflict"
  )
    return null;
  const current = error.problem.current;
  if (
    !current ||
    typeof current !== "object" ||
    !("id" in current) ||
    !("revision" in current)
  )
    return null;
  return current as Conversation;
}

export const CONVERSATION_CONFLICT_MESSAGE =
  "会话已在其他位置更新。已读取最新内容，请确认后重新提交；本次输入已保留。";
