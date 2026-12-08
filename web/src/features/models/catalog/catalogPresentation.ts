import type { ModelCategory } from "@features/models/api";
import { providerKindLabel } from "@features/models/metadata";
import type {
  CatalogModel,
  CatalogProvider,
  ModelCatalogValue,
} from "./catalogTypes";

export const catalogTabs = [
  { id: "all", label: "全部" },
  { id: "text", label: "文本生成" },
  { id: "image", label: "图像生成" },
  { id: "video", label: "视频生成" },
  { id: "audio", label: "音频生成" },
] as const;
export type CatalogTab = (typeof catalogTabs)[number]["id"];
export type CatalogRow = {
  model: CatalogModel;
  provider: CatalogProvider;
  protocolLabel: string;
};
export function catalogRows(value: ModelCatalogValue): CatalogRow[] {
  return value.providers.flatMap((provider) =>
    provider.models.map((model) => ({
      model,
      provider,
      protocolLabel: providerKindLabel[provider.kind] ?? provider.kind,
    })),
  );
}
export function filterCatalogRows(
  rows: CatalogRow[],
  categories: ModelCategory[],
  filters: {
    tab: CatalogTab;
    search: string;
    protocol: string;
    capability: string;
  },
) {
  const types = new Map(
    categories.map((category) => [category.id, category.type]),
  );
  const search = filters.search.trim().toLocaleLowerCase();
  return rows.filter(
    ({ model, provider }) =>
      (filters.tab === "all" ||
        model.categories.some(
          (category) => types.get(category) === filters.tab,
        )) &&
      (!search ||
        `${model.label} ${model.slug}`.toLocaleLowerCase().includes(search)) &&
      (!filters.protocol || provider.kind === filters.protocol) &&
      (!filters.capability ||
        model.capabilities.some(
          (capability) => capability === filters.capability,
        )),
  );
}
export function catalogModelStatus(
  model: CatalogModel,
  provider: CatalogProvider,
) {
  if (model.availability === "retired") return "接入已退役";
  if (!provider.enabled) return "连接已停用";
  if (model.availability && model.availability !== "ready")
    return {
      retired: "接入已退役",
      not_installed: "本地模型未安装",
      stopped: "本地服务已停止",
      unsupported_platform: "当前平台不支持",
    }[model.availability];
  return model.enabled ? "已启用" : "模型已停用";
}
export function modelTestMode(model: CatalogModel, provider: CatalogProvider) {
  if (model.availability && model.availability !== "ready") return null;
  if (
    ["openai", "deepseek", "anthropic"].includes(provider.kind) &&
    model.capabilities.includes("chat")
  )
    return "chat";
  if (["volcengine_image"].includes(provider.kind)) return "image";
  if (
    ["zealman_video", "volcengine_video", "autodl_video"].includes(
      provider.kind,
    )
  )
    return "video";
  if (
    ["openai"].includes(provider.kind) &&
    model.capabilities.includes("speech_recognition")
  )
    return "speech";
  if (
    ["local_qwen_tts", "local_zonos_tts"].includes(provider.kind) &&
    model.capabilities.includes("speech_synthesis")
  )
    return "synthesis";
  if (model.capabilities.includes("video_enhancement")) return "enhancement";
  return null;
}
