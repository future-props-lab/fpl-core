import type { Detail } from "../model/protocol";
import type {
  ActionExecutionScope,
  ApprovalTransport,
  AssistantActionOutcome,
} from "../application/approval";
import { readAssistantActionStream } from "./approvalStream.ts";

type ApprovalRequestInit = {
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  signal?: AbortSignal;
};
export type ApprovalHttpPort = {
  readJson: <T>(path: string, init?: ApprovalRequestInit) => Promise<T>;
  request: (
    path: string,
    init?: ApprovalRequestInit,
  ) => Promise<{ body: ReadableStream<Uint8Array> | null }>;
};
const actionPath = (scope: ActionExecutionScope) =>
  `/v1/amadeus/conversations/${encodeURIComponent(scope.conversationId)}/actions/${encodeURIComponent(scope.actionId)}`;

/** Only this adapter knows Core's finite action routes; hosts supply their session transport. */
export function createAssistantApprovalTransport(
  http: ApprovalHttpPort,
): ApprovalTransport {
  const outcome = async (scope: ActionExecutionScope, suffix: string) => {
    const value = await http.readJson<AssistantActionOutcome>(
      actionPath(scope) + suffix,
      { method: "POST" },
    );
    if (value.id !== scope.actionId)
      throw new Error("操作回执不属于原审批，请核对原记录。");
    return value;
  };
  return {
    readDetail: (id, signal) =>
      http.readJson<Detail>(
        `/v1/amadeus/conversations/${encodeURIComponent(id)}`,
        { signal },
      ),
    decide: (scope, sha256, approve) =>
      http.readJson(actionPath(scope) + "/decision", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ arguments_sha256: sha256, approve }),
      }),
    execute: (scope) => outcome(scope, "/execute"),
    executeScript: async (scope, onOutput) => {
      const response = await http.request(
        actionPath(scope) + "/execute/stream",
        { method: "POST" },
      );
      return readAssistantActionStream(response.body, onOutput, scope.actionId);
    },
    cancel: (scope) => outcome(scope, "/cancel"),
  };
}
