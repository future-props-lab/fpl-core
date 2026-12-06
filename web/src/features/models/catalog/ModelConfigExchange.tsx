import { useRef, useState } from "react";
import { Download, Upload } from "lucide-react";
import { requestApi } from "@platform/api/client";
import { coreProduct } from "@platform/embedded";
import { CatalogDialog } from "./CatalogDialog";

type ExchangeDocument = {
  format: "fpl-model-config";
  version: 1;
  credentials_included: false;
  providers: { models: unknown[] }[];
};

/** Shared product UI; the public Core contract validates every imported field. */
export function ModelConfigExchange({ revision, canWrite, onImported }: {
  revision: number;
  canWrite: boolean;
  onImported: () => Promise<unknown>;
}) {
  const input = useRef<HTMLInputElement>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState<{
    name: string; document: ExchangeDocument; expected: number;
  } | null>(null);
  if (!coreProduct()) return null;
  const exportFile = async () => {
    if (pending) return;
    setPending(true);
    setError("");
    try {
      const response = await requestApi("/v1/model-config/export");
      const url = URL.createObjectURL(await response.blob());
      const link = document.createElement("a");
      link.href = url;
      link.download = "fpl-model-config.json";
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "配置导出失败");
    } finally { setPending(false); }
  };
  const selectFile = async (file: File) => {
    setError("");
    try {
      if (file.size > 2 * 1024 * 1024) throw Error("模型配置文件不能超过 2 MiB。");
      const value = JSON.parse(await file.text()) as ExchangeDocument;
      if (value?.format !== "fpl-model-config" || value.version !== 1 ||
          value.credentials_included !== false || !Array.isArray(value.providers) ||
          value.providers.some((p) => !p || !Array.isArray(p.models)))
        throw Error("请选择不含密钥的 FPL 模型配置文件。");
      setDraft({ name: file.name, document: value, expected: revision });
    } catch (cause) { setError(cause instanceof Error ? cause.message : "配置文件无法读取"); }
  };
  return <>
    <button className="btn" disabled={pending} onClick={() => void exportFile()}>
      <Download size={15} aria-hidden /> 导出模型配置
    </button>
    <button className="btn" disabled={!canWrite || pending} onClick={() => input.current?.click()}>
      <Upload size={15} aria-hidden /> 导入模型配置
    </button>
    <input ref={input} type="file" accept="application/json,.json" aria-label="模型配置文件" hidden
      onChange={(event) => {
        const file = event.currentTarget.files?.[0]; event.currentTarget.value = "";
        if (file) void selectFile(file);
      }} />
    {error && <span className="mc-error" role="alert">{error}</span>}
    {draft && <CatalogDialog title="导入模型配置" label="确认添加配置" onClose={() => setDraft(null)}
      onSave={async () => {
        if (!canWrite) throw Error("当前没有修改配置的权限");
        try {
          await requestApi("/v1/model-config/imports", { method: "POST",
            headers: { "Content-Type": "application/json" }, body: JSON.stringify({
              expected_catalog_revision: draft.expected, mode: "merge", document: draft.document,
            }),
          });
        } finally { await onImported(); }
      }}>
      <p>{draft.name}</p>
      <p>将向当前工坊添加 {draft.document.providers.length} 个连接、
        {draft.document.providers.reduce((n, p) => n + p.models.length, 0)} 个模型。
        现有配置保留，各工坊独立保存。</p>
      <p className="mc-help">文件不包含 API Key；导入后在当前工坊填写密钥。</p>
    </CatalogDialog>}
  </>;
}
