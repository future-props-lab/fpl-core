import { useState, useId, useRef } from "react";
import {
  ChevronRight,
  CircleAlert,
  CircleCheck,
  Layers,
  LoaderCircle,
  Wrench,
} from "lucide-react";
import type { DisplayItem } from "../model/displayTimeline";
import { readDisclosure, saveDisclosure } from "./disclosure";
import {
  toolKey,
  toolLabel,
  stepTarget,
  toolStatusLabel,
} from "./activityFormatting";
// Adapted from Happier a2c45c86804b ToolCallsGroupView (MIT).
const collapsedToolPreviewCount = 3;

export function ToolActivity({
  item,
  storageKey,
  selected,
  inspect,
}: {
  item: Extract<DisplayItem, { kind: "milestone" }>;
  storageKey?: string;
  selected?: string | null;
  inspect?: (key: string) => void;
}) {
  const [expanded, setExpanded] = useState(() => readDisclosure(storageKey));
  const contentId = useId();
  const header = useRef<HTMLButtonElement>(null);
  const setOpen = (next: boolean) => {
    setExpanded(next);
    saveDisclosure(storageKey, next);
  };
  const visibleSteps = expanded
    ? item.steps
    : item.steps.slice(-collapsedToolPreviewCount);
  const hiddenCount = item.count - visibleSteps.length;
  const statusLabel =
    item.status === "failed"
      ? "部分步骤失败"
      : item.status === "running"
        ? "进行中"
        : "已完成";
  const StatusIcon =
    item.status === "failed"
      ? CircleAlert
      : item.status === "running"
        ? LoaderCircle
        : CircleCheck;
  return (
    <section className="amadeus-tool-activity">
      <button
        type="button"
        aria-label={`工具调用 · ${item.count} · ${statusLabel}`}
        aria-expanded={expanded}
        aria-controls={contentId}
        onClick={() => setOpen(!expanded)}
        ref={header}
        className="amadeus-tool-group-header"
      >
        <Layers size={16} aria-hidden />
        <span>工具调用 · {item.count}</span>
        <StatusIcon
          size={15}
          aria-hidden
          className="amadeus-tool-group-status"
          data-status={item.status}
        />
        <ChevronRight
          size={15}
          aria-hidden
          className="amadeus-tool-group-chevron"
        />
      </button>
      <div id={contentId} className="amadeus-tool-group-body">
        {hiddenCount > 0 && (
          <button
            type="button"
            className="amadeus-tool-group-more"
            onClick={() => {
              setOpen(true);
              header.current?.focus();
            }}
          >
            +{hiddenCount} 更多…
          </button>
        )}
        <ul>
          {visibleSteps.map((step) => {
            const key = toolKey(step);
            const label = toolLabel(step.action?.tool_name || step.name);
            const target = stepTarget(step);
            const status =
              toolStatusLabel[step.displayStatus] || step.displayStatus;
            const content = (
              <>
                <Wrench size={14} aria-hidden />
                <span className="amadeus-tool-row-name">{label}</span>
                {target && (
                  <span className="amadeus-tool-row-target" title={target}>
                    {target}
                  </span>
                )}
                {step.displayStatus === "running" && (
                  <LoaderCircle size={12} aria-hidden />
                )}
              </>
            );
            return (
              <li key={key}>
                {inspect ? (
                  <button
                    type="button"
                    className="amadeus-tool-row"
                    aria-label={`${label}${target ? ` · ${target}` : ""} · ${status}`}
                    aria-pressed={selected === key}
                    onClick={() => inspect(key)}
                  >
                    {content}
                  </button>
                ) : (
                  <span className="amadeus-tool-row">{content}</span>
                )}
              </li>
            );
          })}
        </ul>
      </div>
    </section>
  );
}
