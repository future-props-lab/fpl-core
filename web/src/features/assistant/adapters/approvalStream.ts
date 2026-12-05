import type { AssistantActionOutcome } from "../application/approval";

/** Reads a finite subscription; disconnecting it never sends an action cancel. */
export async function readAssistantActionStream(
  body: ReadableStream<Uint8Array> | null,
  onOutput: (text: string) => void,
  actionId: string,
): Promise<AssistantActionOutcome> {
  const reader = body?.getReader();
  if (!reader) throw new Error("脚本输出流不可用");
  const decoder = new TextDecoder();
  let buffer = "";
  let completed: AssistantActionOutcome | undefined;
  let finished = false;
  const consume = (line: string) => {
    if (!line.trim()) return;
    if (line.length > 8 << 20) throw new Error("脚本输出帧超过限制");
    const event = JSON.parse(line) as {
      type?: string;
      text?: unknown;
      action?: AssistantActionOutcome;
      message?: unknown;
    };
    if (event.type === "output" && typeof event.text === "string") {
      if (completed) throw new Error("脚本结束回执后仍有输出");
      onOutput(event.text);
    } else if (
      event.type === "end" &&
      event.action &&
      typeof event.action.status === "string"
    ) {
      if (completed) throw new Error("脚本输出包含重复结束回执");
      if (event.action.id !== actionId)
        throw new Error("脚本结束回执不属于本次操作");
      completed = event.action;
    } else if (event.type === "error") {
      throw new Error(
        typeof event.message === "string" ? event.message : "脚本执行失败",
      );
    } else {
      throw new Error("脚本输出帧无效");
    }
  };
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split("\n");
      buffer = lines.pop() || "";
      for (const line of lines) consume(line);
      if (buffer.length > 8 << 20) throw new Error("脚本输出帧超过限制");
    }
    buffer += decoder.decode();
    consume(buffer);
    if (!completed) throw new Error("脚本输出流提前中断，请核对已有回执");
    finished = true;
    return completed;
  } finally {
    if (!finished) await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}
