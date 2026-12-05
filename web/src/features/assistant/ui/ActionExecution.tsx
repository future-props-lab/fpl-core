import type { ActionExecutionState } from "../application/approval";

export function ActionExecution({
  execution,
  onCancel,
}: {
  execution: ActionExecutionState;
  onCancel?: (actionId: string) => Promise<void>;
}) {
  const running = execution.status === "running" || execution.cancelling;
  const script = execution.toolName === "run_script";
  return (
    <section
      className="amadeus-action-card"
      aria-label={script ? "脚本执行" : "操作执行"}
    >
      <header>
        <strong>{script ? "脚本输出" : "操作状态"}</strong>
        <span role="status">
          {execution.cancelling
            ? "正在停止，等待回执…"
            : execution.status === "completed"
              ? "已完成 · 收到回执"
              : execution.status === "unknown"
                ? "结果待核实，不会自动重试"
                : execution.status === "failed"
                  ? "执行失败 · 已保留回执"
                  : execution.status === "cancelled"
                    ? "已取消"
                    : execution.status === "approved"
                      ? "已批准 · 尚未提交执行"
                      : "执行中"}
        </span>
      </header>
      {execution.output && (
        <pre
          aria-label="脚本输出"
          style={{
            maxHeight: "18rem",
            overflow: "auto",
            whiteSpace: "pre-wrap",
          }}
        >
          {execution.output}
        </pre>
      )}
      {execution.cancelError && <p role="alert">{execution.cancelError}</p>}
      {running && onCancel && (
        <button
          type="button"
          disabled={execution.cancelling}
          onClick={() => void onCancel(execution.actionId)}
        >
          {script ? "停止脚本" : "停止操作"}
        </button>
      )}
    </section>
  );
}
