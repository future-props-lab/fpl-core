import { ApiError, unwrap } from "@platform/api/client";
import { problemDetailMessage } from "@platform/api/errors";

type Feature = "调用日志" | "删除调用日志" | "旧测试记录" | "日志复现包";

function unavailable(feature: Feature, reason: string) {
  return feature === "删除调用日志"
    ? `${reason}删除调用日志的结果未确认，请先刷新列表核对。`
    : `${reason}${feature}暂不可用。`;
}

async function historyResult<T>(
  feature: Feature,
  request: Promise<T>,
): Promise<T> {
  try {
    return await request;
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    const { status, problem } = error;
    const missing =
      [404, 405, 501].includes(status) &&
      (["route_not_found", "method_not_allowed", "not_implemented"].includes(
        problem.code ?? "",
      ) ||
        (!problem.code &&
          /^(?:not found|method not allowed|not implemented)?$/i.test(
            problemDetailMessage(problem, ""),
          )));
    const unavailableCapability =
      [404, 405, 501, 503].includes(status) &&
      problem.code === "capability_unavailable";
    if (!missing && !unavailableCapability) throw error;

    const message = unavailable(
      feature,
      status === 404
        ? "未找到接口或记录。"
        : `当前服务无法提供此操作（HTTP ${status}）。`,
    );
    throw new ApiError(message, { ...problem, detail: message }, status);
  }
}

// Some embedded hosts serve the app shell for unmatched API paths.
// Inspect the body before parsing it or offering a download.
function rejectWebPage(
  feature: Feature,
  body: string,
  contentType?: string | null,
) {
  if (
    (/^text\/html\b/i.test(contentType ?? "") &&
      body.trimStart().startsWith("<")) ||
    /^\s*(?:<!doctype\s+html\b|<html\b|<head\b|<body\b)/i.test(body)
  )
    throw new Error(unavailable(feature, "服务返回了网页。"));
}

export async function historyJson<T>(
  feature: Feature,
  result: { data?: string; error?: unknown; response: Response },
): Promise<T> {
  const text = await historyResult(feature, unwrap(result));
  if (text === undefined) return text as T; // 204
  rejectWebPage(feature, text, result.response.headers.get("Content-Type"));
  return JSON.parse(text);
}

export async function historyBundle(request: Promise<Blob>) {
  const blob = await historyResult("日志复现包", request);
  rejectWebPage("日志复现包", await blob.slice(0, 512).text(), blob.type);
  return blob;
}
