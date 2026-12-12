import { ApiError } from "@platform/api/errors";

export function isRevisionConflict(error: unknown) {
  return (
    error instanceof ApiError && error.problem.code === "revision_conflict"
  );
}

export function toolConfigurationError(error: unknown) {
  if (isRevisionConflict(error)) {
    return "配置已被其他操作更新，当前输入已保留。请关闭后重新打开最新配置再合并修改。";
  }
  return error instanceof Error ? error.message : "操作失败，请稍后重试。";
}
