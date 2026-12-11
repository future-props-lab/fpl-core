export type EditorPhase =
  "idle" | "saving" | "blocked" | "ready" | "stopping" | "failed";
export type EditorSessionState = { phase: EditorPhase; operation: string };
export type EditorSessionInput = {
  id: string;
  operation?: string;
  saved?: boolean;
  error?: string;
  close?: boolean;
  /** Release a clean lease while its window stays mounted. */
  idle?: boolean;
};
export type EditorSessionPort = {
  inspect(
    signal: AbortSignal,
  ): Promise<{ supported: boolean; serviceScope: string }>;
  poll(
    input: EditorSessionInput,
    options?: { signal?: AbortSignal; keepalive?: boolean },
  ): Promise<EditorSessionState>;
};
export type EditorBrowserRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;

/** Fixed public routes; application request/credential handling stays injected. */
export function createEditorSessionPort(options: {
  application: string;
  request: EditorBrowserRequest;
  legacySupport?: boolean;
}): EditorSessionPort {
  return {
    async inspect(signal) {
      const response = await options.request("/ready", { signal });
      if (!response.ok) throw new Error("应用尚未就绪，请稍后重试。");
      const ready = await response.json();
      if (ready.application !== options.application)
        throw new Error("编辑连接属于其他应用。");
      return {
        supported:
          (Array.isArray(ready.capabilities) &&
            ready.capabilities.includes("editor-save-barrier")) ||
          options.legacySupport === true,
        serviceScope: `${response.url || options.application}:${ready.instance || ready.storage_root_id || "legacy"}`,
      };
    },
    async poll(input, requestOptions) {
      const response = await options.request("/v1/app/editor-session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
        signal: requestOptions?.signal,
        keepalive: requestOptions?.keepalive,
      });
      if (!response.ok) throw new Error("编辑会话尚未确认，请保持窗口并重试。");
      const state = await response.json();
      if (
        !["idle", "saving", "blocked", "ready", "stopping", "failed"].includes(
          state.phase,
        ) ||
        typeof state.operation !== "string"
      )
        throw new Error("编辑会话响应无效。");
      return state;
    },
  };
}
