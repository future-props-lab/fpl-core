import { useState } from "react";
import { Brain, ChevronRight } from "lucide-react";
import type { Run } from "../model/protocol";
import { usageFields } from "../model/conversationUsage";
import { readDisclosure, saveDisclosure } from "./disclosure";
import { TranscriptMarkdown } from "./TranscriptMarkdown";
const runStatusLabel: Record<string, string> = {
  completed: "本轮已完成",
  failed: "运行失败",
  cancelled: "运行已取消",
  interrupted: "运行已中断",
  waiting_approval: "等待审批",
  waiting_question: "等待回答",
  running: "运行中",
  cancelling: "正在取消",
};

export function RunSummary({ run, label }: { run: Run; label?: string }) {
  const format = (value: number) => value.toLocaleString("zh-CN");
  const usage = run.usage;
  const tokens = usageFields.flatMap(([key, label]) => {
    const value = usage?.[key];
    return value == null ? [] : [`${label} ${format(value)}`];
  });
  const { context_used: used, context_limit: limit } = usage || {};
  const context =
    used != null
      ? `上下文 ${format(used)}${limit != null ? ` / ${format(limit)}` : ""} Tokens`
      : limit != null
        ? `上下文上限 ${format(limit)} Tokens`
        : null;
  const isFailure = ["failed", "cancelled", "interrupted"].includes(run.status);
  const settings = [
    run.agent_model,
    run.reasoning_effort && `推理 ${run.reasoning_effort}`,
    run.model_variant && `变体 ${run.model_variant}`,
    run.harness_effort && `推理 ${run.harness_effort}`,
    run.service_tier === "fast" && "快档",
  ].filter(Boolean);
  return (
    <div className="amadeus-run-summary" aria-label="本轮状态与用量">
      <div
        className={isFailure ? "amadeus-run-status" : undefined}
        role={isFailure ? "status" : undefined}
      >
        {label || runStatusLabel[run.status] || run.status}
        {run.error_message && ` · ${run.error_message}`}
      </div>
      {!!settings.length && <span>{settings.join(" · ")}</span>}
      {!!tokens.length && <span>Token · {tokens.join(" · ")}</span>}
      {context && <span>{context}</span>}
      {!tokens.length && !context && <span>用量未记录</span>}
    </div>
  );
}

// Adapted from Happier a2c45c86804b ThinkingTimelineRow (MIT).
export function ReasoningRow({
  text,
  storageKey,
}: {
  text: string;
  storageKey?: string;
}) {
  const [open, setOpen] = useState(() => readDisclosure(storageKey));
  const preview = text.trim().split(/\r?\n/, 1)[0];
  return (
    <details
      className="amadeus-reasoning-summary"
      open={open}
      onToggle={(event) => {
        const next = event.currentTarget.open;
        setOpen(next);
        saveDisclosure(storageKey, next);
      }}
    >
      <summary>
        <Brain size={14} aria-hidden="true" />
        <strong>思考</strong>
        {!open && <span aria-hidden="true">{preview}</span>}
        <ChevronRight size={14} aria-hidden="true" />
      </summary>
      <div className="amadeus-reasoning-content">
        <TranscriptMarkdown text={text} streaming={false} />
      </div>
    </details>
  );
}
