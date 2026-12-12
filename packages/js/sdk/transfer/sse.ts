type EventOptions<T> = {
  signal: AbortSignal;
  onEvent: (event: T) => void;
};

type Problem = { code?: string; detail?: unknown; [key: string]: unknown };
type SsePorts = {
  send: (path: string, body: unknown, signal: AbortSignal) => Promise<Response>;
  error: (message: string, problem: Problem, status: number) => Error;
};

async function emit<T>(
  lines: string[],
  onEvent: EventOptions<T>["onEvent"],
  invalidJson: () => Error,
) {
  const data = lines.join("\n");
  if (!data) return;
  let event: T;
  try {
    event = JSON.parse(data) as T;
  } catch {
    throw invalidJson();
  }
  // Errors from application code are independent of JSON decoding.
  await onEvent(event);
}

/** Read JSON-valued SSE events. A final unterminated frame is accepted. */
export async function readSse<T>(
  stream: ReadableStream<Uint8Array>,
  { signal, onEvent }: EventOptions<T>,
  invalidJson: () => Error = () => new SyntaxError("流式事件不是有效的 JSON"),
): Promise<void> {
  const reader = stream.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let lines: string[] = [];
  // Cleanup must not replace the caller's original error or block its delivery.
  const cancel = (reason: unknown) => {
    void reader.cancel(reason).catch(() => {});
  };
  const abort = () => cancel(signal.reason);
  signal.addEventListener("abort", abort, { once: true });
  try {
    signal.throwIfAborted();
    while (true) {
      const { value, done } = await reader.read();
      signal.throwIfAborted();
      buffer += decoder.decode(value, { stream: !done });
      // A trailing CR may be the first half of CRLF split between chunks.
      const trailingCR = !done && buffer.endsWith("\r");
      const parts = (trailingCR ? buffer.slice(0, -1) : buffer).split(
        /\r\n|\r|\n/,
      );
      buffer = done ? "" : (parts.pop() ?? "") + (trailingCR ? "\r" : "");
      for (const line of parts) {
        if (line === "") {
          if (lines.length) {
            await emit(lines, onEvent, invalidJson);
            signal.throwIfAborted();
            lines = [];
          }
        } else if (line === "data" || line.startsWith("data:")) {
          lines.push(line.slice(5).replace(/^ /, ""));
        }
      }
      if (done) break;
    }
    if (lines.length) await emit(lines, onEvent, invalidJson);
    signal.throwIfAborted();
  } catch (error) {
    cancel(error);
    throw error;
  } finally {
    signal.removeEventListener("abort", abort);
    reader.releaseLock();
  }
}

function errorMessage(problem: Problem, fallback: string) {
  const detail = problem.detail;
  if (typeof detail === "string" && detail) return detail;
  if (detail && typeof detail === "object") {
    const nested = detail as Record<string, unknown>;
    if (typeof nested.message === "string" && nested.message)
      return nested.message;
    if (typeof nested.detail === "string" && nested.detail)
      return nested.detail;
  }
  return typeof problem.message === "string" && problem.message
    ? problem.message
    : fallback;
}

export function createSseClient({ send, error }: SsePorts) {
  return async function postSse<T>({
    path,
    body,
    signal,
    onEvent,
    defaultErrorMessage,
  }: EventOptions<T> & {
    path: string;
    body: unknown;
    defaultErrorMessage: string;
  }) {
    signal.throwIfAborted();
    const response = await send(path, body, signal);
    if (!response.ok) {
      const problem = (await response.json().catch(() => null)) ?? {};
      signal.throwIfAborted();
      throw error(
        errorMessage(problem, defaultErrorMessage),
        problem,
        response.status,
      );
    }
    if (!response.body) {
      throw error(
        "浏览器不支持流式响应",
        { code: "stream_unavailable", detail: "响应没有可读取的数据流" },
        0,
      );
    }
    await readSse(response.body, { signal, onEvent }, () =>
      error(
        "流式响应格式无效",
        { code: "invalid_sse_event", detail: "流式事件不是有效的 JSON" },
        0,
      ),
    );
  };
}
