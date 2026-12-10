/** Pure input policy shared by workshops. No service, credentials or React state. */
export type NumericSpec = { default?: number | null; minimum: number; maximum: number; step?: number };
export type Field = { label: string; type: "number" | "string" | "boolean"; default?: unknown; choices?: readonly string[]; minimum?: number; maximum?: number; step?: number; required?: boolean };
export type Declaration = {
  id: string; provider_id?: string; kind: string; sizes?: string[]; supports_seed?: boolean | null;
  max_reference_images?: number; reference_mime_types?: string[];
  parameter_fields?: Record<string, Field> | null;
  video_capabilities?: {
    duration_min: number; duration_max: number; default_duration?: number | null; supports_auto_duration?: boolean;
    resolutions: string[]; default_resolution?: string | null; ratios: string[]; default_ratio?: string | null;
    supports_duration?: boolean; supports_ratio?: boolean; supports_seed?: boolean; seed_minimum?: number; seed_maximum?: number;
    supports_watermark?: boolean; supports_generate_audio?: boolean; default_generate_audio?: boolean;
    supported_modes?: string[]; reference_limits: Record<string, number>; reference_mime_types?: Record<string, string[]>;
  } | null;
  workflow_capabilities?: { parameters: Record<string, NumericSpec>; supports_ratio: boolean; reference_limits: Record<string, number>; reference_mime_types?: Record<string, string[]>; max_reference_bytes?: number | null } | null;
};
export function generationFields(option?: Declaration | null): Record<string, Field> {
  if (!option) return {};
  if (option.parameter_fields) return option.parameter_fields;
  const fields: Record<string, Field> = {}, c = option.video_capabilities, w = option.workflow_capabilities;
  if (option.kind === "image") {
    if (option.sizes?.length) fields.size = { label: "尺寸", type: "string", choices: option.sizes, default: option.sizes[0], required: true };
    if (option.supports_seed) fields.seed = { label: "种子", type: "number", minimum: 0, step: 1 };
    return fields;
  }
  if (w) {
    fields.duration = { label: "时长", type: "number", minimum: 4, maximum: 15, step: 1, required: true };
    // ZEALMAN requires duration, but supplies defaults for optional controls.
    for (const [key, spec] of Object.entries(w.parameters)) fields[key] = { label: ({ width: "宽度", height: "高度", seed: "种子", megapixels: "百万像素", upscale_factor: "放大倍率" } as Record<string,string>)[key] ?? key, type: "number", ...spec, required: false };
    if (w.supports_ratio) fields.ratio = { label: "比例", type: "string", choices: ["16:9", "9:16", "4:3", "3:4", "1:1"], default: "16:9", required: false };
    return fields;
  }
  if (!c) return fields;
  if (c.supports_duration !== false) fields.duration = { label: "时长", type: "number", minimum: c.duration_min, maximum: c.duration_max, step: 1, default: c.default_duration ?? c.duration_min, required: true };
  if (c.resolutions.length) fields.resolution = { label: "分辨率", type: "string", choices: c.resolutions, default: c.default_resolution ?? c.resolutions[0], required: true };
  if (c.supports_ratio !== false && c.ratios.length) fields.ratio = { label: "比例", type: "string", choices: c.ratios, default: c.default_ratio ?? c.ratios[0], required: true };
  if (c.supports_watermark) fields.watermark = { label: "保留水印", type: "boolean", default: true };
  if (c.supports_generate_audio) fields.generate_audio = { label: "生成音频", type: "boolean", default: c.default_generate_audio ?? false };
  if (c.supports_seed) fields.seed = { label: "种子", type: "number", minimum: c.seed_minimum, maximum: c.seed_maximum, step: 1 };
  if (c.supported_modes?.length) fields.mode = { label: "输入方式", type: "string", choices: c.supported_modes, default: c.supported_modes[0], required: true };
  return fields;
}
export function parameterDefaults(fields: Record<string, Field>) {
  return Object.fromEntries(Object.entries(fields).filter(([, f]) => f.default != null && f.required !== false).map(([key, f]) => [key, f.default]));
}
/** Unknown fields are never forwarded; invalid known values stay visible to fix. */
export function projectParameters(fields: Record<string, Field>, values: Record<string, unknown>) {
  return { ...parameterDefaults(fields), ...Object.fromEntries(Object.entries(values).filter(([key]) => Object.hasOwn(fields, key))) };
}
/** Keep large integral multipart fields in decimal form through draft JSON. */
export function numericParameterValue(field: Field, text: string): number | string {
  if (!text) return "";
  const value = Number(text);
  if (field.step === 1 && !Number.isSafeInteger(value) && /^-?\d+$/.test(text)) return text;
  return value;
}
export function parameterError(fields: Record<string, Field>, values: Record<string, unknown>) {
  for (const key of Object.keys(values)) if (!Object.hasOwn(fields, key)) return `接口未确认参数 ${key}，请移除此项或补齐接口声明。`;
  for (const [key, f] of Object.entries(fields)) {
    const v = values[key];
    if (v == null || v === "") { if (f.required && f.default == null) return `请填写${f.label}（${key}）。`; continue; }
    if (f.type === "number" && f.step === 1 && typeof v === "string" && /^-?\d+$/.test(v)) {
      const exact = BigInt(v);
      if ((f.minimum != null && exact < BigInt(Math.ceil(f.minimum))) ||
          (f.maximum != null && exact > BigInt(Math.floor(f.maximum))))
        return `${f.label}（${key}）超出允许范围。`;
      continue;
    }
    if (typeof v !== f.type) return `${f.label}（${key}）必须是${f.type === "number" ? "数字" : f.type === "boolean" ? "开关值" : "文本"}。`;
    if (typeof v === "number" && f.step === 1 && !Number.isSafeInteger(v)) return `${f.label}（${key}）必须是可精确表示的整数。`;
    if (typeof v === "number" && (!Number.isFinite(v) || (f.minimum != null && v < f.minimum) || (f.maximum != null && v > f.maximum))) return `${f.label}（${key}）超出允许范围 ${f.minimum ?? "不限"}–${f.maximum ?? "不限"}。`;
    if (typeof v === "number" && f.step && Math.abs((v - (f.minimum ?? 0)) / f.step - Math.round((v - (f.minimum ?? 0)) / f.step)) > 1e-7) return `${f.label}（${key}）必须按 ${f.step} 递增。`;
    if (f.choices && !f.choices.includes(String(v))) return `${f.label}（${key}）须选择：${f.choices.join("、")}。`;
  }
  return "";
}
export type InputMedia = { id: string; mime_type: string; name?: string; byte_size?: number };
export const mediaKind = (mime: string) => mime.startsWith("image/") ? "image" : mime.startsWith("audio/") ? "audio" : mime.startsWith("video/") ? "video" : "file";
export function referencePolicy(files: InputMedia[], limits: Record<string, number>, omitted: readonly string[], formats?: Record<string, string[]>, maxBytes?: number | null, maxFileBytes?: number) {
  const active: InputMedia[] = [], reasons: Record<string, string> = {}, counts: Record<string, number> = {};
  let error = "";
  for (const f of files) {
    const kind = mediaKind(f.mime_type), limit = limits[kind];
    if (omitted.includes(f.id)) { reasons[f.id] = "本次不使用：已手动取消"; continue; }
    if (limit == null || limit <= 0) { reasons[f.id] = limit === 0 ? "本次不使用：接口不支持此类素材" : "本次不使用：接口未声明此类素材"; continue; }
    active.push(f); counts[kind] = (counts[kind] ?? 0) + 1;
    if (maxFileBytes && (f.byte_size ?? 0) > maxFileBytes) error ||= `素材“${f.name ?? f.id}”大小 ${((f.byte_size ?? 0) / 1024 / 1024).toFixed(1)} MB，单个上限 ${Math.round(maxFileBytes / 1024 / 1024)} MB；请取消参与或替换。`;
    if (formats?.[kind]?.length && !formats[kind].includes(f.mime_type)) error ||= `素材“${f.name ?? f.id}”格式 ${f.mime_type} 不受支持，请取消参与或替换。`;
  }
  for (const [kind, count] of Object.entries(counts)) if (count > limits[kind]) error ||= `${({image:"图片",audio:"音频",video:"视频",file:"文件"} as Record<string,string>)[kind]}本次参与 ${count} 个，上限 ${limits[kind]} 个；请手动确认参与素材。`;
  if (maxBytes && active.reduce((n, f) => n + (f.byte_size ?? 0), 0) > maxBytes) error ||= `本次素材总大小超过 ${Math.round(maxBytes / 1024 / 1024)} MB，请调整参与项。`;
  return { active, reasons, counts, error };
}
export const modelParameterKey = (connection: string, model: string, capability: string) => JSON.stringify([connection, model, capability]);

/** Confirmed standard protocol parameters. Model-specific options need their
 * own declaration; protocol support does not imply a model supports every value. */
export function protocolFields(capability: string, model?: string): Record<string, Field> {
  if (["chat", "vision", "tools"].includes(capability)) return {
    temperature: { label: "温度", type: "number" },
    top_p: { label: "采样概率", type: "number" },
    max_tokens: { label: "输出长度上限", type: "number", minimum: 1, step: 1 },
  };
  if (capability === "speech_synthesis") return {
    voice: { label: "音色 ID", type: "string", ...(["qwen3-tts-0.6b-base", "qwen3-tts-1.7b-base", "zonos3-mini"].includes(model ?? "") ? { default: "default" } : {}) },
    speed: { label: "语速", type: "number", minimum: .25, maximum: 4 },
    response_format: { label: "音频格式", type: "string", choices: ["wav", "mp3", "opus", "flac", "aac", "pcm"] },
  };
  if (capability === "speech_recognition") return {
    language: { label: "语言代码", type: "string" },
    response_format: { label: "转录格式", type: "string", choices: ["json", "verbose_json"] },
    prompt: { label: "转录提示", type: "string" },
    temperature: { label: "温度", type: "number" },
  };
  return {};
}
