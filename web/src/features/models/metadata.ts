import type { ProviderInput } from "@features/models/api";

export const providerMetadata = {
  local_ffmpeg: {
    label: "本地 FFmpeg",
    optionLabel: "本地 FFmpeg · 视频清晰增强",
  },
  local_relayvsr: {
    label: "本地 RelayVSR",
    optionLabel: "本地 RelayVSR · Metal 托管",
  },
  local_zonos_tts: {
    label: "本地 ZONOS3 语音",
    optionLabel: "本地 ZONOS3 · 克隆与情绪控制",
  },
  local_qwen_tts: {
    label: "本地 Qwen 语音",
    optionLabel: "本地 Qwen · MLX 托管",
  },
  volcengine_video: {
    label: "火山方舟视频",
    optionLabel: "火山方舟 · Seedance 2.0 / 2.5",
  },
  volcengine_image: {
    label: "火山方舟图片",
    optionLabel: "火山方舟 · Seedream 原生多图",
  },
  openai: { label: "OpenAI 兼容", optionLabel: "OpenAI 兼容" },
  openai_responses: {
    label: "OpenAI Responses 兼容",
    optionLabel: "OpenAI Responses 兼容",
  },
  a2a: { label: "A2A 智能体", optionLabel: "A2A 智能体" },
  deepseek: { label: "DeepSeek 官方", optionLabel: "DeepSeek 官方" },
  anthropic: { label: "Anthropic", optionLabel: "Anthropic" },
  autodl_video: {
    label: "AutoDL 工作流",
    optionLabel: "AutoDL · zealman 视频工作流",
  },
  zealman_video: {
    label: "ZEALMAN 视频",
    optionLabel: "ZEALMAN · H3 工作流视频",
  },
} satisfies Record<
  ProviderInput["kind"],
  { label: string; optionLabel: string }
>;

export type ProviderKind = keyof typeof providerMetadata;

export const capabilityMetadata = {
  speech_synthesis: { label: "语音合成" },
  chat: { label: "对话" },
  vision: { label: "图像理解" },
  tools: { label: "工具" },
  image_generation: { label: "图像生成" },
  video_generation: { label: "视频生成" },
  video_enhancement: { label: "视频增强" },
  audio_generation: { label: "音频生成" },
  speech_recognition: { label: "语音识别" },
  voice: { label: "端到端语音" },
} as const;

export type ModelCapability = keyof typeof capabilityMetadata;

export const providerKindLabel = Object.fromEntries(
  Object.entries(providerMetadata).map(([kind, metadata]) => [
    kind,
    metadata.label,
  ]),
) as Record<ProviderKind, string>;

export const capabilityLabel = Object.fromEntries(
  Object.entries(capabilityMetadata).map(([capability, metadata]) => [
    capability,
    metadata.label,
  ]),
) as Record<ModelCapability, string>;

export const providerKindOptions = Object.entries(providerMetadata)
  .filter(([kind]) =>
    ["openai", "openai_responses", "deepseek", "a2a"].includes(kind),
  )
  .map(([value, metadata]) => ({
    value: value as ProviderKind,
    label: metadata.optionLabel,
  }));

export const modelCapabilities = Object.keys(capabilityMetadata).filter(
  (capability) => capability !== "voice" && capability !== "video_enhancement",
) as ModelCapability[];
