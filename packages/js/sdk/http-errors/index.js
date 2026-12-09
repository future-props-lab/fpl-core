export function parseProblemDetail(value) {
    return value !== null && typeof value === "object" && !Array.isArray(value)
        ? value : {};
}
// Only render public error fields. Never stringify input, request bodies,
// headers, stack traces or arbitrary objects from validation responses.
function publicReason(value, depth = 0) {
    if (depth > 4)
        return "";
    if (typeof value === "string")
        return value.trim().slice(0, 1200);
    if (Array.isArray(value)) {
        return [...new Set(value.map(item => publicReason(item, depth + 1)).filter(Boolean))].slice(0, 3).join("；");
    }
    if (!value || typeof value !== "object")
        return "";
    const item = value;
    const reason = publicReason(item.detail, depth + 1) || publicReason(item.message, depth + 1) || publicReason(item.msg, depth + 1) || publicReason(item.reason, depth + 1);
    const path = Array.isArray(item.loc)
        ? item.loc.filter(part => typeof part === "string" || typeof part === "number").filter(part => !["body", "query", "path"].includes(String(part))).join(".")
        : typeof item.field === "string" ? item.field : typeof item.path === "string" ? item.path : "";
    if (reason)
        return path ? `${path.slice(0, 160)}：${reason}` : reason;
    return publicReason(item.errors, depth + 1) || publicReason(item.issues, depth + 1) || publicReason(item.error, depth + 1) || publicReason(item.title, depth + 1);
}
export function problemDetailMessage(problem, fallback = "请求失败，请稍后重试") {
    return publicReason(problem) || fallback;
}
export class ApiError extends Error {
    problem;
    status;
    constructor(message, problem, status) {
        super(message);
        this.problem = problem;
        this.status = status;
    }
}
const statusReasons = {
    400: "请求参数不正确，请检查输入内容。",
    401: "登录已失效或接口密钥无效，请重新登录或检查接入配置。",
    403: "当前账号没有执行此操作的权限。",
    404: "请求的资源或接口不存在，可能已被删除。",
    409: "内容版本或任务状态冲突，请核对当前状态。",
    413: "上传文件或请求内容超过接口大小限制，请减小文件后重试。",
    422: "输入参数未通过校验，接口未返回具体字段，请检查必填项、格式和范围。",
    429: "请求过于频繁或额度不足，请查看接入状态后再试。",
    502: "上游服务返回异常，请检查模型服务是否可用。",
    503: "服务暂不可用或正在更新，请稍后核对请求状态。",
    504: "等待上游服务响应超时，请先核对原任务，避免重复提交。",
};
export function apiErrorMessage(error, fallback = "请求失败，请稍后重试") {
    if (error instanceof ApiError)
        return problemDetailMessage(error.problem, (error.message && error.message !== "请求失败，请稍后重试" ? error.message : statusReasons[error.status]) || fallback);
    if (error instanceof TypeError && /fetch|network|load failed/i.test(error.message))
        return "无法连接服务，请检查网络和服务运行状态；已提交的任务请先核对结果。";
    return error instanceof Error && error.message ? error.message : fallback;
}
