import { programAsset } from "@platform/programAsset";
import { ResponsiveImage } from "@shared/ui/ResponsiveImage";

export type LogoKey =
  | "openai"
  | "anthropic"
  | "gemini"
  | "deepseek"
  | "qwen"
  | "kimi"
  | "glm"
  | "minimax"
  | "mistral"
  | "grok"
  | "volcengine"
  | "doubao"
  | "hunyuan"
  | "zimage"
  | "autodl"
  | "comfyui"
  | "zealman"
  | "worldline"
  | "localSpeech"
  | "local";

export const LOGO_PRESETS: { key: LogoKey; label: string }[] = [
  { key: "openai", label: "OpenAI" },
  { key: "anthropic", label: "Anthropic" },
  { key: "gemini", label: "Google Gemini" },
  { key: "deepseek", label: "DeepSeek" },
  { key: "qwen", label: "通义千问 Qwen" },
  { key: "kimi", label: "Kimi / Moonshot" },
  { key: "glm", label: "智谱 GLM" },
  { key: "minimax", label: "MiniMax" },
  { key: "mistral", label: "Mistral" },
  { key: "grok", label: "xAI Grok" },
  { key: "volcengine", label: "火山方舟" },
  { key: "doubao", label: "豆包 Doubao" },
  { key: "hunyuan", label: "腾讯混元 Hunyuan" },
  { key: "zimage", label: "Z-Image" },
  { key: "autodl", label: "AutoDL / ComfyUI" },
  { key: "comfyui", label: "ComfyUI" },
  { key: "zealman", label: "ZEALMAN" },
  { key: "worldline", label: "World Line" },
  { key: "localSpeech", label: "本地语音" },
  { key: "local", label: "本地模型" },
];

const kindDefault: Record<string, LogoKey> = {
  openai: "openai",
  openai_responses: "openai",
  a2a: "anthropic",
  anthropic: "anthropic",
  deepseek: "deepseek",
  volcengine_image: "volcengine",
  volcengine_video: "volcengine",
  zealman_video: "zealman",
  autodl_video: "autodl",
  local_qwen_tts: "qwen",
  local_zonos_tts: "local",
  local_relayvsr: "local",
  local_ffmpeg: "local",
};

const PRESET_KEYS = new Set(LOGO_PRESETS.map((item) => item.key));

function isImageSource(value: string) {
  return /^(data:|https?:|\/|blob:)/.test(value);
}

/** Renders a brand mark for a preset key, or an uploaded image when the icon
 * is a URL/data URL. Falls back to the provider kind's mark. */
export function ProviderIcon({
  kind,
  icon,
  size = 20,
}: {
  kind: string;
  icon?: string | null;
  size?: number;
}) {
  const value = icon?.trim() ?? "";
  const fallback = kindDefault[kind] ?? "openai";
  if (value && isImageSource(value)) {
    return (
      <img
        className="provider-brand-icon"
        src={value}
        width={size}
        height={size}
        alt=""
        aria-hidden="true"
        style={{ objectFit: "contain" }}
      />
    );
  }
  const path =
    value === "modelhub" /* older catalogs stored the pre-rename key */
      ? "worldline"
      : value;
  const key = (
    path && PRESET_KEYS.has(path as LogoKey) ? path : fallback
  ) as LogoKey;
  return <PresetMark name={key} size={size} />;
}

function Badge({
  text,
  color,
  size,
  textColor = "#fff",
}: {
  text: string;
  color: string;
  size: number;
  textColor?: string;
}) {
  return (
    <span
      className="provider-brand-icon provider-brand-badge"
      style={{
        width: size,
        height: size,
        borderRadius: Math.max(4, size * 0.24),
        background: color,
        color: textColor,
        fontSize: size * (text.length >= 2 ? 0.4 : 0.5),
      }}
      aria-hidden="true"
    >
      {text}
    </span>
  );
}

const IMAGE_MARKS: Partial<Record<LogoKey, string>> = {
  gemini: "gemini-logo.svg",
  deepseek: "deepseek-logo.svg",
  qwen: "qwen-logo.svg",
  glm: "glm-logo.svg",
  minimax: "minimax-logo.svg",
  mistral: "mistral-logo.svg",
  volcengine: "volcengine-logo.svg",
  doubao: "doubao-logo.svg",
  hunyuan: "hunyuan-logo.svg",
  zimage: "zimage-logo.png",
  comfyui: "comfyui-logo.svg",
  worldline: "worldline-logo.png",
};

function PresetMark({ name, size }: { name: LogoKey; size: number }) {
  const file = IMAGE_MARKS[name];
  if (file) {
    return (
      <ResponsiveImage
        className="provider-brand-icon"
        src={programAsset(`/providers/${file}`)}
        width={size}
        height={size}
        alt=""
        aria-hidden="true"
      />
    );
  }
  if (name === "local") return <Badge text="L" color="#5B6472" size={size} />;
  if (name === "localSpeech")
    return (
      <svg
        className="provider-brand-icon"
        width={size}
        height={size}
        viewBox="0 0 24 24"
        fill="none"
        stroke="var(--text-strong)"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
        focusable="false"
      >
        <path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z" />
        <path d="M19 10v2a7 7 0 0 1-14 0v-2" />
        <path d="M12 19v3" />
      </svg>
    );
  return (
    <svg
      className="provider-brand-icon"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      aria-hidden="true"
      focusable="false"
    >
      {name === "kimi" ? (
        <>
          <path
            fill="#1783FF"
            d="M21.846 0a1.923 1.923 0 110 3.846H20.15a.226.226 0 01-.227-.226V1.923C19.923.861 20.784 0 21.846 0z"
          />
          <path
            fill="var(--text-strong)"
            d="M11.065 11.199l7.257-7.2c.137-.136.06-.41-.116-.41H14.3a.164.164 0 00-.117.051l-7.82 7.756c-.122.12-.302.013-.302-.179V3.82c0-.127-.083-.23-.185-.23H3.186c-.103 0-.186.103-.186.23V19.77c0 .128.083.23.186.23h2.69c.103 0 .186-.102.186-.23v-3.25c0-.069.025-.135.069-.178l2.424-2.406a.158.158 0 01.205-.023l6.484 4.772a7.677 7.677 0 003.453 1.283c.108.012.2-.095.2-.23v-3.06c0-.117-.07-.212-.164-.227a5.028 5.028 0 01-2.027-.807l-5.613-4.064c-.117-.078-.132-.279-.028-.381z"
          />
        </>
      ) : name === "grok" ? (
        <path
          fill="var(--text-strong)"
          fillRule="evenodd"
          d="M6.469 8.776L16.512 23h-4.464L2.005 8.776H6.47zm-.004 7.9l2.233 3.164L6.467 23H2l4.465-6.324zM22 2.582V23h-3.659V7.764L22 2.582zM22 1l-9.952 14.095-2.233-3.163L17.533 1H22z"
        />
      ) : name === "autodl" ? (
        <path
          fill="var(--text-strong)"
          d="M8 3h8l6 9-6 9H8l-6-9Zm2 4-4 5 4 5h4l4-5-4-5Zm0 3h4v4h-4Z"
        />
      ) : name === "zealman" ? (
        <path fill="var(--text-strong)" d="M3 4h18v3L8 17h13v3H3v-3L16 7H3Z" />
      ) : name === "openai" ? (
        <path
          fill="var(--text-strong)"
          d="M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.0729zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712.7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464zM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.872zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667zm2.0107-3.0231-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66zM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813zm1.0976-2.3654l2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z"
        />
      ) : (
        <path
          fill="#D97757"
          d="M17.3041 3.541h-3.6718l6.696 16.918H24Zm-10.6082 0L0 20.459h3.7442l1.3693-3.5527h7.0052l1.3693 3.5528h3.7442L10.5363 3.5409Zm-.3712 10.2232 2.2914-5.9456 2.2914 5.9456Z"
        />
      )}
    </svg>
  );
}
