export type JsonRecord = Record<string, unknown>;
type TraceRole = "system" | "user" | "assistant" | "tool";

export type TraceMessage = {
  id: string;
  role: TraceRole;
  label: string;
  content: string;
  attachments?: JsonRecord[];
};

const roleLabels: Record<TraceRole, string> = {
  system: "系统指令",
  user: "用户",
  assistant: "助手",
  tool: "工具",
};

function isRecord(value: unknown): value is JsonRecord {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readableJson(value: unknown): string {
  if (typeof value === "string") return value;
  if (value == null) return "";
  return JSON.stringify(value, null, 2);
}

function contentText(value: unknown): string {
  if (!Array.isArray(value)) return readableJson(value);
  return value
    .map((part) => {
      if (!isRecord(part)) return readableJson(part);
      if (typeof part.text === "string") return part.text;
      if (typeof part.content === "string") return part.content;
      if (part.type === "image" || part.type === "image_url") return "[图片]";
      return readableJson(part);
    })
    .filter(Boolean)
    .join("\n");
}

function normalizeRole(value: unknown): TraceRole {
  if (value === "system" || value === "user" || value === "assistant")
    return value;
  return "tool";
}

function toolMessages(value: unknown, prefix: string): TraceMessage[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).map((call, index) => {
    const fn = isRecord(call.function) ? call.function : call;
    const name = typeof fn.name === "string" ? fn.name : "未命名工具";
    const args = fn.arguments ?? fn.input ?? call.arguments ?? call.input ?? {};
    return {
      id: `${prefix}-tool-${index}`,
      role: "tool",
      label: `工具调用 · ${name}`,
      content: readableJson(args),
    };
  });
}

function parseMessage(value: unknown, id: string): TraceMessage[] {
  if (!isRecord(value)) return [];
  const role = normalizeRole(value.role);
  const content = contentText(value.content ?? value.text ?? value.output);
  const name = typeof value.name === "string" ? value.name : "";
  const attachments = Array.isArray(value.attachments)
    ? value.attachments.filter(isRecord)
    : undefined;
  const message =
    content || attachments?.length
      ? [
          {
            id,
            role,
            label: name ? `${roleLabels[role]} · ${name}` : roleLabels[role],
            content,
            attachments,
          },
        ]
      : [];
  return [...message, ...toolMessages(value.tool_calls, id)];
}

export function requestMessages(request: JsonRecord): TraceMessage[] {
  const result: TraceMessage[] = [];
  const system = contentText(request.system ?? request.system_prompt);
  if (system) {
    result.push({
      id: "system",
      role: "system",
      label: "系统指令",
      content: system,
    });
  }
  if (Array.isArray(request.messages)) {
    request.messages.forEach((message, index) => {
      result.push(...parseMessage(message, `request-${index}`));
    });
  } else {
    const prompt = contentText(request.prompt ?? request.input);
    if (prompt)
      result.push({
        id: "prompt",
        role: "user",
        label: "用户",
        content: prompt,
      });
  }

  return result;
}

function firstChoice(response: JsonRecord): JsonRecord | null {
  const choices = Array.isArray(response.choices)
    ? response.choices.filter(isRecord)
    : [];
  return choices[0] ?? null;
}

function responseMessage(response: JsonRecord): JsonRecord | null {
  if (isRecord(response.message)) return response.message;
  const choice = firstChoice(response);
  return choice && isRecord(choice.message) ? choice.message : null;
}

export function responseContent(response: JsonRecord): string {
  const message = responseMessage(response);
  if (message) return contentText(message.content ?? message.text);
  return contentText(response.content ?? response.output ?? response.text);
}

export function responseFinishReason(response: JsonRecord): string {
  const choice = firstChoice(response);
  return String(
    response.finish_reason ??
      choice?.finish_reason ??
      response.run_status ??
      "—",
  );
}

export function responseTools(response: JsonRecord): JsonRecord[] {
  if (Array.isArray(response.actions)) return response.actions.filter(isRecord);
  const message = responseMessage(response);
  const source = message?.tool_calls ?? response.tool_calls;
  return Array.isArray(source) ? source.filter(isRecord) : [];
}

export function integerValue(...values: unknown[]): number | null {
  const match = values.find((value) => typeof value === "number");
  return typeof match === "number" ? match : null;
}

export function approximateTokens(value: string): number {
  if (!value) return 0;
  let tokens = 0;
  for (const character of value) {
    tokens += /[\u3400-\u9fff]/.test(character) ? 1 : 0.25;
  }
  return Math.max(1, Math.ceil(tokens));
}
