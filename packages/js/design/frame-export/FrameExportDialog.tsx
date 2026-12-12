/** @jsxRuntime automatic */
import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ComponentType,
} from "react";
import { Download, ImageDown, X } from "lucide-react";
import { createPortal } from "react-dom";
import { useDrawerFocus } from "@fpl/controls/dialog-focus";
import { CustomSelect } from "@fpl/controls/select";
import {
  buildFrameFileName,
  encodeFrameSnapshot,
  FRAME_FORMAT_OPTIONS,
  formatFramePlaybackTime,
  MIME_BY_FRAME_FORMAT,
  sanitizeExportBaseName,
  type FrameSnapshot,
  type ImageFormat,
} from "./index";
import "@fpl/controls/custom-select.css";
import "./frame-export-dialog.css";

export type FrameExportProps = {
  baseName: string;
  destination: string;
  initialTime: number;
  maxTime: number;
  step: number;
  loadSnapshot: (
    capturedAt: number,
    signal: AbortSignal,
  ) => Promise<FrameSnapshot>;
  onClose: () => void;
  onSave: (file: File) => Promise<void>;
};

function downloadFrameBlob(blob: Blob, filename: string) {
  const anchor = document.createElement("a");
  const url = URL.createObjectURL(blob);
  try {
    anchor.href = url;
    anchor.download = filename;
    document.body.append(anchor);
    anchor.click();
  } finally {
    anchor.remove();
    URL.revokeObjectURL(url);
  }
}

function usePreview(
  initialTime: number,
  maxTime: number,
  loadSnapshot: FrameExportProps["loadSnapshot"],
) {
  const clamp = (time: number) => Math.min(Math.max(time, 0), maxTime);
  const [request, setRequest] = useState(() => ({
    time: clamp(initialTime),
    delay: 0,
  }));
  const [snapshot, setSnapshot] = useState<FrameSnapshot>();
  const [previewUrl, setPreviewUrl] = useState<string>();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const loader = useRef(loadSnapshot);
  useLayoutEffect(() => {
    loader.current = loadSnapshot;
  }, [loadSnapshot]);

  // A host may re-render during progress or ignore abort. Only the most
  // recent committed selection can publish a preview or enable export.
  useLayoutEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setLoadError("");
    const timer = window.setTimeout(async () => {
      try {
        const snapshot = await loader.current(request.time, signal);
        if (signal.aborted) return;
        setSnapshot(snapshot);
      } catch (error) {
        if (signal.aborted) return;
        setSnapshot(undefined);
        setLoadError(
          error instanceof Error ? error.message : "当前视频帧读取失败。",
        );
      } finally {
        if (!signal.aborted) setLoading(false);
      }
    }, request.delay);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [request]);
  // Allocate only for committed state. An unmounted or superseded render
  // may never run a cleanup for a URL created inside the loader promise.
  useLayoutEffect(() => {
    if (!snapshot) {
      setPreviewUrl(undefined);
      return;
    }
    const url = URL.createObjectURL(snapshot.blob);
    setPreviewUrl(url);
    return () => URL.revokeObjectURL(url);
  }, [snapshot]);
  return {
    selectedTime: request.time,
    select: (time: number, delay: number) =>
      setRequest({ time: clamp(time), delay }),
    snapshot,
    previewUrl,
    loading,
    loadError,
  };
}

export function createFrameExportDialog({
  LoadingScene,
  ResponsiveImage,
}: {
  LoadingScene: ComponentType;
  ResponsiveImage: ComponentType<{ src: string; alt: string }>;
}) {
  return function FrameExportDialog({
    baseName,
    destination,
    initialTime,
    maxTime,
    step,
    loadSnapshot,
    onClose,
    onSave,
  }: FrameExportProps) {
    const upperTime = Math.max(0, maxTime);
    const safeStep = Math.max(0.001, step);
    const titleId = useId();
    const onCloseRef = useRef(onClose);
    const savingRef = useRef<AbortController | null>(null);
    const { selectedTime, select, snapshot, previewUrl, loading, loadError } =
      usePreview(initialTime, upperTime, loadSnapshot);
    const [format, setFormat] = useState<ImageFormat>("png");
    const [quality, setQuality] = useState(92);
    const [name, setName] = useState(() => sanitizeExportBaseName(baseName));
    const [includeTimestamp, setIncludeTimestamp] = useState(true);
    const [saving, setSaving] = useState(false);
    const [saveError, setSaveError] = useState("");
    const [savedFile, setSavedFile] = useState<File>();
    const locked = saving || !!savedFile;
    const error = loadError || saveError;
    useLayoutEffect(() => {
      onCloseRef.current = onClose;
    }, [onClose]);
    const dialog = useDrawerFocus(
      () => {
        if (!savingRef.current) onCloseRef.current();
      },
      true,
      false,
    );
    const saveButton = useRef<HTMLButtonElement>(null);
    useLayoutEffect(() => {
      // Disabling every control would otherwise send Delete and editor
      // shortcuts to the underlying canvas via document.body.
      if (saving) dialog.current?.focus({ preventScroll: true });
      else if (saveError && document.activeElement === dialog.current)
        saveButton.current?.focus({ preventScroll: true });
    }, [dialog, saving, saveError]);
    useLayoutEffect(() => {
      const previousOverflow = document.body.style.overflow;
      document.body.style.overflow = "hidden";
      return () => {
        savingRef.current?.abort();
        document.body.style.overflow = previousOverflow;
      };
    }, []);

    const filename = buildFrameFileName(
      name,
      format,
      selectedTime,
      includeTimestamp,
    );
    const selectTime = (value: number, delay = 180) => {
      if (savingRef.current || savedFile) return;
      setSaveError("");
      select(value, delay);
    };
    const snapshotIsCurrent =
      snapshot !== undefined &&
      Math.abs(snapshot.capturedAt - selectedTime) <=
        Math.max(0.0005, safeStep / 2);
    const downloadSavedFile = (file: File) => {
      try {
        downloadFrameBlob(file, file.name);
      } catch (error) {
        // The project write succeeded. A local download retry must not
        // create another asset or insert the frame twice.
        setSavedFile(file);
        setSaveError(
          "项目已保存。" +
            (error instanceof Error ? error.message : "无法启动下载。"),
        );
        return;
      }
      onCloseRef.current();
    };
    const exportFrame = async () => {
      if (savedFile) return downloadSavedFile(savedFile);
      if (
        !snapshot ||
        !snapshotIsCurrent ||
        loading ||
        savingRef.current ||
        !name.trim()
      )
        return;
      const controller = new AbortController();
      savingRef.current = controller;
      const { signal } = controller;
      setSaving(true);
      setSaveError("");
      try {
        const blob = await encodeFrameSnapshot(
          snapshot,
          format,
          quality,
          signal,
        );
        if (signal.aborted) return;
        const file = new File([blob], filename, {
          type: MIME_BY_FRAME_FORMAT[format],
        });
        // The workshop owns authorization and uncertain writes. Never cancel
        // or retry its upload; unmount only invalidates this continuation.
        await onSave(file);
        if (signal.aborted) return;
        downloadSavedFile(file);
      } catch (error) {
        if (!signal.aborted)
          setSaveError(
            error instanceof Error ? error.message : "视频帧导出失败。",
          );
      } finally {
        if (!signal.aborted) {
          savingRef.current = null;
          setSaving(false);
        }
      }
    };

    return createPortal(
      <div
        className="frame-export-backdrop"
        role="presentation"
        onMouseDown={(event) => {
          if (event.target !== event.currentTarget) return;
          event.preventDefault();
          if (!savingRef.current) onClose();
        }}
      >
        <section
          ref={dialog}
          tabIndex={-1}
          className="frame-export-dialog"
          role="dialog"
          aria-modal="true"
          aria-busy={saving}
          aria-labelledby={titleId}
          onKeyDown={(event) => {
            if (savingRef.current) {
              event.preventDefault();
              event.stopPropagation();
            } else if (
              event.nativeEvent.isComposing ||
              (event.key !== "Tab" && event.key !== "Escape")
            ) {
              event.stopPropagation();
            }
          }}
        >
          <header>
            <div>
              <span className="frame-export-heading-icon">
                <ImageDown aria-hidden />
              </span>
              <div>
                <h2 id={titleId}>导出当前视频帧</h2>
                <p>{destination}</p>
              </div>
            </div>
            <button
              type="button"
              aria-label="关闭视频帧导出设置"
              disabled={saving}
              onClick={onClose}
            >
              <X aria-hidden />
            </button>
          </header>

          <div className="frame-export-body">
            <div className="frame-export-viewer">
              <div className="frame-export-preview">
                {loading && !previewUrl ? (
                  <span className="frame-export-loading">
                    <LoadingScene /> 正在锁定当前画面…
                  </span>
                ) : previewUrl && snapshot ? (
                  <>
                    <ResponsiveImage
                      src={previewUrl}
                      alt="当前导出视频帧预览"
                    />
                    <span className="frame-export-preview-details">
                      {snapshot.width} × {snapshot.height} ·{" "}
                      {formatFramePlaybackTime(snapshot.capturedAt)}
                    </span>
                  </>
                ) : (
                  <span className="frame-export-loading">当前画面无法预览</span>
                )}
                {loading && previewUrl ? (
                  <span className="frame-export-refreshing">
                    <LoadingScene /> 正在刷新所选画面…
                  </span>
                ) : null}
              </div>
              <div className="frame-export-scrubber">
                <label>
                  <span className="frame-export-sr-only">导出视频帧时间点</span>
                  <input
                    type="range"
                    min="0"
                    max={upperTime}
                    step={safeStep}
                    value={selectedTime}
                    disabled={upperTime <= 0 || locked}
                    aria-label="导出视频帧时间点"
                    aria-valuetext={formatFramePlaybackTime(selectedTime)}
                    onChange={(event) =>
                      selectTime(Number(event.currentTarget.value))
                    }
                    onPointerUp={() => selectTime(selectedTime, 0)}
                    onPointerCancel={() => selectTime(selectedTime, 0)}
                    style={
                      {
                        "--frame-export-progress": `${upperTime ? (selectedTime / upperTime) * 100 : 0}%`,
                      } as CSSProperties
                    }
                  />
                </label>
                <span>
                  <strong>{formatFramePlaybackTime(selectedTime)}</strong>
                  <i>/ {formatFramePlaybackTime(upperTime)}</i>
                </span>
              </div>
            </div>

            <div className="frame-export-settings" aria-label="视频帧导出设置">
              <label>
                <span>图片格式</span>
                <CustomSelect
                  disabled={locked}
                  ariaLabel="选择视频帧图片格式"
                  value={format}
                  options={FRAME_FORMAT_OPTIONS}
                  onChange={(value) => setFormat(value as ImageFormat)}
                />
              </label>
              {format !== "png" ? (
                <label>
                  <span>
                    图片质量 <strong>{quality}%</strong>
                  </span>
                  <input
                    disabled={locked}
                    aria-label="视频帧图片质量"
                    type="range"
                    min="10"
                    max="100"
                    value={quality}
                    onChange={(event) => setQuality(Number(event.target.value))}
                  />
                </label>
              ) : null}
              <label>
                <span>文件名</span>
                <input
                  disabled={locked}
                  aria-label="视频帧文件名"
                  maxLength={100}
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                />
              </label>
              <label className="frame-export-timestamp">
                <input
                  disabled={locked}
                  type="checkbox"
                  checked={includeTimestamp}
                  onChange={(event) =>
                    setIncludeTimestamp(event.target.checked)
                  }
                />
                <span>在文件名中包含当前时间点</span>
              </label>
              <output aria-label="视频帧输出文件名">{filename}</output>
            </div>
          </div>

          {error ? (
            <p className="frame-export-error" role="alert">
              <span>{error}</span>
              {loadError && (
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => selectTime(selectedTime, 0)}
                >
                  重试此帧
                </button>
              )}
            </p>
          ) : null}

          <footer>
            <button type="button" disabled={saving} onClick={onClose}>
              {savedFile ? "关闭" : "取消"}
            </button>
            <button
              ref={saveButton}
              type="button"
              className="primary"
              disabled={!snapshotIsCurrent || loading || saving || !name.trim()}
              onClick={() => void exportFrame()}
            >
              {saving ? (
                <>
                  <LoadingScene /> 正在导出…
                </>
              ) : (
                <>
                  <Download aria-hidden />{" "}
                  {savedFile ? "重新下载" : "导出并保存"}
                </>
              )}
            </button>
          </footer>
        </section>
      </div>,
      document.body,
    );
  };
}
