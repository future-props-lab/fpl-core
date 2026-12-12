import { useState } from "react";
import { LoadingState } from "@shared/ui/LoadingState";
import { ToggleButton } from "./components";
import type { McpInput, ToolApiInput } from "./api";

type ToolOptions = Pick<
  McpInput | ToolApiInput,
  "tags" | "enabled" | "sensitive_result"
>;

export function ToolFormOptions({
  value,
  onChange,
  pending,
  invalid = false,
  onCancel,
}: {
  value: ToolOptions;
  onChange: (patch: Partial<ToolOptions>) => void;
  pending: boolean;
  invalid?: boolean;
  onCancel: () => void;
}) {
  // Keep separators and whitespace while editing. Only the request gets normalized tags.
  const [tags, setTags] = useState(() => value.tags?.join(", ") ?? "");
  return (
    <>
      <label className="integration-field full">
        <span>标签（逗号分隔）</span>
        <input
          value={tags}
          onChange={(event) => {
            const text = event.target.value;
            setTags(text);
            onChange({
              tags: text
                .split(",")
                .map((tag) => tag.trim())
                .filter(Boolean),
            });
          }}
        />
      </label>
      <label className="integration-field full">
        <span>敏感工具结果</span>
        <ToggleButton
          value={value.sensitive_result || false}
          onChange={(sensitive_result) => onChange({ sensitive_result })}
        />
      </label>
      <ToggleButton
        value={value.enabled}
        onChange={(enabled) => onChange({ enabled })}
      />
      <footer className="integration-form-actions">
        <button type="button" className="btn" onClick={onCancel}>
          取消
        </button>
        <button
          type="submit"
          className="btn primary"
          disabled={pending || invalid}
        >
          {pending ? <LoadingState variant="inline" label="保存中…" /> : "保存"}
        </button>
      </footer>
    </>
  );
}
