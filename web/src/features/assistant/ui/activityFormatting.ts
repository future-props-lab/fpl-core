import type { ToolStep } from "../model/displayTimeline";
export function safeJson(value: unknown) {
  return JSON.stringify(
    value,
    (key, item) =>
      /password|token|secret|api.?key|authorization/i.test(key) ? "••••" : item,
    2,
  );
}

export function toolLabel(name: string) {
  if (name.startsWith("fpl_operation:"))
    return `更新业务资源 · ${name.slice("fpl_operation:".length)}`;
  const labels: Record<string, string> = {
    fpl_read: "读取应用数据",
    operations: "查找可用操作",
    fpl_operations: "查找可用操作",
    fpl_operation_read: "读取业务信息",
    execute_workspace: "运行临时脚本",
    save_workspace_file: "保存临时产物",
    video_timeline_batch: "调整视频时间线",
    delegate_readonly: "并行调查",
    run_script: "运行脚本",
    write_script: "创建脚本",
    inspect_video_reference: "检查参考视频帧",
  };
  return labels[name] || name;
}

export function feedbackTitle(content: string) {
  if (content.startsWith("请根据我修订的计划重新思考"))
    return "你提交了计划修订";
  if (content.startsWith("请根据我修订的草稿重新思考"))
    return "你提交了草稿修订";
  if (content.startsWith("旧提案已撤回。请重新读取目标"))
    return "你修改了写入参数，旧提案已撤回";
  return null;
}

export function stepTarget(step: ToolStep) {
  const arguments_ = step.action?.arguments || step.arguments;
  const pathParams = arguments_.path_params;
  const nested =
    pathParams && typeof pathParams === "object" && "project_id" in pathParams
      ? pathParams.project_id
      : undefined;
  return String(
    arguments_.project_id ||
      nested ||
      arguments_.operation ||
      arguments_.path ||
      "",
  );
}

export function toolKey(step: ToolStep) {
  return `${step.runId}:${step.callId}`;
}

export const toolStatusLabel: Record<string, string> = {
  running: "进行中",
  completed: "完成",
  failed: "失败",
  cancelled: "取消",
  interrupted: "中断",
  unknown: "待核实",
  pending: "待批准",
  approved: "已批准",
  rejected: "已拒绝",
};
