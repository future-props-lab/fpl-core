import { useState } from "react";
import { CatalogDialog } from "./CatalogDialog";
import { parseBulkModels } from "./bulkImport";
import type { CatalogProvider, ModelCatalogActions } from "./catalogTypes";

const sample = `[
  {
    "slug": "minimax_h3_zm_u30",
    "label": "H3多图多音频生视频(超清画质)",
    "capabilities": ["video_generation"]
  },
  {
    "slug": "indextts2-v1",
    "label": "indextts2",
    "capabilities": ["speech_synthesis"]
  }
]`;

export function BulkModelImport({
  provider,
  actions,
  onClose,
}: {
  provider: CatalogProvider;
  actions: ModelCatalogActions;
  onClose: () => void;
}) {
  const [text, setText] = useState("");
  const existing = new Set(provider.models.map((model) => model.slug));
  return (
    <CatalogDialog
      title="批量导入模型"
      subtitle={provider.name}
      label="导入"
      onClose={onClose}
      onSave={async () => {
        const parsed = parseBulkModels(text);
        const inputs = parsed.filter((item) => !existing.has(item.slug));
        if (!inputs.length) throw new Error("没有需要导入的新模型。");
        await actions.createModels(provider.id, inputs);
      }}
    >
      <p className="mc-help">
        粘贴 JSON 数组。每项至少包含 slug 和 capabilities。已存在的 slug 会跳过。
      </p>
      <label className="mc-model-description">
        <span>模型 JSON</span>
        <textarea
          rows={14}
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder={sample}
        />
      </label>
      <details className="mc-help">
        <summary>示例</summary>
        <pre>{sample}</pre>
      </details>
    </CatalogDialog>
  );
}
