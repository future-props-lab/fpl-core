import { LoadingState } from "@shared/ui/LoadingState";
import { useId, useState } from "react";
import { IntegrationModal } from "@features/integrations/components";
import type { Skill } from "@features/integrations/api";

import {
  WORKSHOPS,
  publicSkillTags,
  workshopIds,
  withWorkshopTags,
  type WorkshopId,
} from "./workshopScope";

import { parseSkillTags } from "@features/integrations/skillTagValues";

export function SkillTagField({
  value,
  onChange,
  maxCount = 12,
}: {
  maxCount?: number;
  value: string;
  onChange: (value: string) => void;
}) {
  const hintId = useId();
  const count = parseSkillTags(value).length;
  return (
    <label className="integration-field full">
      <span>标签（逗号分隔）</span>
      <input
        value={value}
        onChange={(event) => onChange(event.target.value)}
        aria-describedby={hintId}
        aria-invalid={count > maxCount}
        placeholder="例如：MiniMax H3，视频生成，产品广告"
      />
      <small id={hintId} role={count > maxCount ? "alert" : undefined}>
        {count > maxCount
          ? `最多添加 ${maxCount} 个标签，请减少后保存。`
          : `支持中英文逗号，已添加 ${count}/${maxCount} 个标签。`}
      </small>
    </label>
  );
}

export function SkillTagDialog({
  skill,
  pending,
  error,
  onClose,
  onSave,
}: {
  skill: Skill;
  pending: boolean;
  error: string;
  onClose: () => void;
  onSave: (tags: string[]) => void;
}) {
  const [text, setText] = useState(publicSkillTags(skill.tags).join(", "));
  const [scopes, setScopes] = useState<WorkshopId[]>(
    skill.workshopIds ?? workshopIds(skill),
  );
  const maxCount = 12 - Math.max(scopes.length, 1);
  const tags = publicSkillTags(parseSkillTags(text));
  return (
    <IntegrationModal
      title={`编辑 ${skill.name} 标签与适用工坊`}
      onClose={onClose}
      protect
      pending={pending}
    >
      <form
        className="integration-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (!pending && tags.length <= maxCount)
            onSave(withWorkshopTags(tags, scopes));
        }}
      >
        <SkillWorkshopField value={scopes} onChange={setScopes} />
        <SkillTagField value={text} onChange={setText} maxCount={maxCount} />
        {error ? <p role="alert">{error}</p> : null}
        <footer className="integration-form-actions">
          <button type="button" className="btn" onClick={onClose}>
            取消
          </button>
          <button
            type="submit"
            className="btn primary"
            disabled={pending || tags.length > maxCount}
          >
            {pending ? (
              <LoadingState variant="inline" label="保存中…" />
            ) : (
              "保存"
            )}
          </button>
        </footer>
      </form>
    </IntegrationModal>
  );
}

export function SkillWorkshopField({
  value,
  onChange,
}: {
  value: WorkshopId[];
  onChange: (value: WorkshopId[]) => void;
}) {
  return (
    <fieldset className="skill-workshop-field full">
      <legend>适用工坊</legend>
      <div>
        {WORKSHOPS.map((workshop) => (
          <label key={workshop.id}>
            <input
              type="checkbox"
              checked={value.includes(workshop.id)}
              onChange={(event) =>
                onChange(
                  event.target.checked
                    ? [...value, workshop.id]
                    : value.filter((id) => id !== workshop.id),
                )
              }
            />
            {workshop.name}
          </label>
        ))}
      </div>
      <small>只在勾选的工坊展示；取消当前工坊后，会从当前列表隐藏。</small>
    </fieldset>
  );
}
