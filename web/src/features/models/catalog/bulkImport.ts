import type { ModelInput } from "@features/models/api";
import { modelCapabilities } from "./catalogOptions";

const categories = [
  "text_generation",
  "other_general",
  "speech_synthesis",
  "speech_recognition",
  "music_generation",
  "video_generation",
  "video_enhancement",
  "image_generation",
  "end_to_end_speech",
] as const;

const categoryFor: Record<string, (typeof categories)[number]> = {
  chat: "text_generation",
  vision: "text_generation",
  tools: "text_generation",
  video_generation: "video_generation",
  speech_synthesis: "speech_synthesis",
  speech_recognition: "speech_recognition",
  image_generation: "image_generation",
  video_enhancement: "video_enhancement",
  voice: "end_to_end_speech",
  audio_generation: "other_general",
};

export function parseBulkModels(text: string): ModelInput[] {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    throw new Error("请输入合法的 JSON 数组。");
  }
  if (!Array.isArray(value)) throw new Error("批量导入需要 JSON 数组。");
  const seen = new Set<string>();
  return value.map((item, index) => {
    if (!item || typeof item !== "object" || Array.isArray(item)) {
      throw new Error(`第 ${index + 1} 项不是对象。`);
    }
    const raw = item as Record<string, unknown>;
    const slug = typeof raw.slug === "string" ? raw.slug.trim() : "";
    if (!slug) throw new Error(`第 ${index + 1} 项缺少 slug。`);
    if (slug.length > 160) throw new Error(`第 ${index + 1} 项 slug 超过 160 个字符。`);
    if (seen.has(slug)) throw new Error(`slug 重复：${slug}`);
    seen.add(slug);
    const rawCapabilities = raw.capabilities ?? ["chat"];
    if (!Array.isArray(rawCapabilities) || rawCapabilities.length === 0) {
      throw new Error(`第 ${index + 1} 项 capabilities 必须是非空数组。`);
    }
    const capabilities = rawCapabilities.map((capability) => {
      if (typeof capability !== "string" || !(modelCapabilities as readonly string[]).includes(capability)) {
        throw new Error(`第 ${index + 1} 项包含未知能力：${String(capability)}`);
      }
      return capability as NonNullable<ModelInput["capabilities"]>[number];
    });
    const rawCategories = raw.categories;
    const modelCategories = Array.isArray(rawCategories)
      ? rawCategories.map((category) => {
          if (typeof category !== "string" || !(categories as readonly string[]).includes(category)) {
            throw new Error(`第 ${index + 1} 项包含未知用途：${String(category)}`);
          }
          return category as NonNullable<ModelInput["categories"]>[number];
        })
      : [...new Set(capabilities.map((capability) => categoryFor[capability] ?? "other_general"))];
    return {
      slug,
      label: typeof raw.label === "string" ? raw.label.slice(0, 160) : "",
      description: typeof raw.description === "string" ? raw.description.slice(0, 255) : "",
      capabilities,
      categories: modelCategories,
      enabled: raw.enabled !== false,
    };
  });
}
