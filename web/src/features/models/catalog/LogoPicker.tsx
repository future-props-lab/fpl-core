import { useRef, useState } from "react";
import { ImagePlus, RotateCcw, Upload } from "lucide-react";
import { LOGO_PRESETS, ProviderIcon } from "@shared/ui/ProviderIcon";

async function readAsDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}

async function toIconDataUrl(file: File): Promise<string> {
  if (file.size > 2_000_000) throw new Error("图片不能超过 2 MB");
  if (file.type === "image/svg+xml") {
    const dataUrl = await readAsDataUrl(file);
    if (dataUrl.length > 120_000) throw new Error("SVG 文件过大");
    return dataUrl;
  }
  const bitmap = await createImageBitmap(file);
  try {
    const canvas = document.createElement("canvas");
    canvas.width = 128;
    canvas.height = 128;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("当前环境无法处理图片");
    const scale = Math.min(128 / bitmap.width, 128 / bitmap.height);
    const width = bitmap.width * scale;
    const height = bitmap.height * scale;
    context.drawImage(
      bitmap,
      (128 - width) / 2,
      (128 - height) / 2,
      width,
      height,
    );
    return canvas.toDataURL("image/png");
  } finally {
    bitmap.close();
  }
}

export function LogoPicker({
  kind,
  value,
  onChange,
  disabled,
}: {
  kind: string;
  value: string;
  onChange: (icon: string) => void;
  disabled?: boolean;
}) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [error, setError] = useState("");
  const custom = /^(data:|https?:|\/|blob:)/.test(value.trim());

  const upload = async (file: File | undefined) => {
    if (!file) return;
    setError("");
    try {
      onChange(await toIconDataUrl(file));
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "上传失败");
    } finally {
      if (inputRef.current) inputRef.current.value = "";
    }
  };

  return (
    <div className="mc-logo-field">
      <div className="mc-logo-preview" aria-hidden="true">
        <ProviderIcon kind={kind} icon={value} size={44} />
      </div>
      <div className="mc-logo-picker">
        <div className="mc-logo-presets" role="group" aria-label="选择 Logo">
          <button
            type="button"
            className="mc-logo-choice"
            aria-pressed={!value}
            title="跟随接入协议默认图标"
            disabled={disabled}
            onClick={() => onChange("")}
          >
            <RotateCcw size={18} aria-hidden />
          </button>
          {LOGO_PRESETS.map((preset) => (
            <button
              key={preset.key}
              type="button"
              className="mc-logo-choice"
              aria-pressed={value === preset.key}
              aria-label={preset.label}
              title={preset.label}
              disabled={disabled}
              onClick={() => onChange(preset.key)}
            >
              <ProviderIcon kind={kind} icon={preset.key} size={24} />
            </button>
          ))}
          {custom && (
            <span className="mc-logo-choice is-current" title="当前自定义图标">
              <ProviderIcon kind={kind} icon={value} size={24} />
            </span>
          )}
        </div>
        <div className="mc-logo-actions">
          <button
            type="button"
            className="btn"
            disabled={disabled}
            onClick={() => inputRef.current?.click()}
          >
            <Upload size={15} aria-hidden />
            上传 Logo
          </button>
          <input
            ref={inputRef}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/svg+xml,image/gif"
            hidden
            onChange={(event) => void upload(event.target.files?.[0])}
          />
          <small>
            <ImagePlus size={13} aria-hidden /> 建议方形图片，自动缩放到 128×128
          </small>
        </div>
        {error && (
          <small className="mc-logo-error" role="alert">
            {error}
          </small>
        )}
      </div>
    </div>
  );
}
