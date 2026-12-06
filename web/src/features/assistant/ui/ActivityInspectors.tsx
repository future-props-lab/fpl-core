import { useEffect, useRef, useMemo, useState, type ReactNode } from "react";
import { X, Wrench, FileCode } from "lucide-react";
import { CustomSelect } from "../../../shared/ui/CustomSelect";
import type { ToolStep } from "../model/displayTimeline";
import {
  toolKey,
  stepTarget,
  toolLabel,
  toolStatusLabel,
  safeJson,
} from "./activityFormatting";
function InspectorFrame({
  name,
  title,
  icon,
  closeLabel,
  onClose,
  children,
}: {
  name: string;
  title: string;
  icon: ReactNode;
  closeLabel: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const close = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const previous = document.activeElement;
    close.current?.focus({ preventScroll: true });
    return () => {
      if (previous instanceof HTMLElement && previous.isConnected) {
        previous.focus({ preventScroll: true });
      }
    };
  }, []);
  return (
    <aside
      className="amadeus-execution-inspector"
      aria-label={name}
      onKeyDown={(event) => {
        if (event.key === "Escape" && !event.defaultPrevented) {
          event.stopPropagation();
          onClose();
        }
      }}
    >
      <header>
        <div className="amadeus-detail-tab">
          {icon}
          <h2 title={title}>{title}</h2>
        </div>
        <button
          ref={close}
          type="button"
          aria-label={closeLabel}
          onClick={onClose}
        >
          <X size={16} aria-hidden />
        </button>
      </header>
      {children}
    </aside>
  );
}

export function ExecutionInspector({
  tools,
  selected,
  onSelect,
  onClose,
}: {
  tools: ToolStep[];
  selected: string | null;
  onSelect: (key: string) => void;
  onClose: () => void;
}) {
  const active =
    tools.find((step) => toolKey(step) === selected) || tools.at(-1);
  if (!active) return null;
  const target = stepTarget(active);
  const result = active.action?.result ?? active.result;
  const label = toolLabel(active.action?.tool_name || active.name);
  return (
    <InspectorFrame
      name="执行详情"
      title={label}
      icon={<Wrench size={15} aria-hidden />}
      closeLabel="收起执行详情"
      onClose={onClose}
    >
      <div className="amadeus-detail-toolbar">
        <CustomSelect
          ariaLabel="查看其他工具调用"
          className="amadeus-detail-tool-picker"
          value={toolKey(active)}
          onChange={onSelect}
          options={tools.map((step, index) => {
            const name = toolLabel(step.action?.tool_name || step.name);
            const target = stepTarget(step);
            return {
              value: toolKey(step),
              label: `${index + 1} · ${name}${target ? ` · ${target}` : ""}`,
            };
          })}
        />
        <span>
          {toolStatusLabel[active.displayStatus] || active.displayStatus}
        </span>
      </div>
      <div className="amadeus-inspector-scroll">
        {target && <p className="amadeus-detail-target">{target}</p>}
        {active.children.length > 0 && (
          <ul className="amadeus-detail-children">
            {active.children.map((child) => (
              <li key={child.id}>
                {child.task} ·{" "}
                {child.status === "done"
                  ? "完成"
                  : child.status === "failed"
                    ? "失败"
                    : "进行中"}
              </li>
            ))}
          </ul>
        )}
        <section aria-label="工具回执">
          <h3>回执</h3>
          {result === undefined ? (
            <p>暂无回执</p>
          ) : (
            <pre>{safeJson(result)}</pre>
          )}
        </section>
        <details>
          <summary>调用参数</summary>
          <pre>{safeJson(active.action?.arguments || active.arguments)}</pre>
        </details>
      </div>
    </InspectorFrame>
  );
}

// The FPL work file is read through the existing account-scoped preview API.
export function FileInspector({
  file,
  onClose,
}: {
  file: { name: string; text: string; imageUrl?: string };
  onClose: () => void;
}) {
  const [imageFailed, setImageFailed] = useState(false);
  useEffect(() => setImageFailed(false), [file.imageUrl]);
  const lineNumbers = useMemo(() => {
    const lineCount = file.text.split("\n").length;
    return lineCount <= 10_000
      ? Array.from({ length: lineCount }, (_, index) => index + 1).join("\n")
      : "";
  }, [file.text]);
  return (
    <InspectorFrame
      name="文件预览"
      title={file.name}
      icon={<FileCode size={15} aria-hidden />}
      closeLabel="关闭文件预览"
      onClose={onClose}
    >
      <div
        className="amadeus-detail-file"
        tabIndex={0}
        role="region"
        aria-label={file.name}
      >
        {file.imageUrl ? (
          imageFailed ? <p role="alert">图片无法解码，请下载原文件核对。</p> :
            <img src={file.imageUrl} alt={file.name} onError={() => setImageFailed(true)} style={{display:"block", maxWidth:"100%", height:"auto", objectFit:"contain"}} />
        ) : <>
          {lineNumbers && <pre aria-hidden="true">{lineNumbers}</pre>}
          <pre>{file.text}</pre>
        </>}
      </div>
    </InspectorFrame>
  );
}
