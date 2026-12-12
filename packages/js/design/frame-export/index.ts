export type ImageFormat = "png" | "jpeg" | "webp";

export type FrameSnapshot = {
  blob: Blob;
  capturedAt: number;
  width: number;
  height: number;
};

export const FRAME_FORMAT_OPTIONS = [
  { value: "png", label: "PNG", description: "无损画质，文件较大" },
  { value: "jpeg", label: "JPEG", description: "通用格式，体积较小" },
  { value: "webp", label: "WebP", description: "高压缩率，适合网页" },
];

export const MIME_BY_FRAME_FORMAT: Record<ImageFormat, string> = {
  png: "image/png",
  jpeg: "image/jpeg",
  webp: "image/webp",
};

const EXTENSION_BY_FORMAT: Record<ImageFormat, string> = {
  png: "png",
  jpeg: "jpg",
  webp: "webp",
};

function pad(value: number, length = 2): string {
  return String(value).padStart(length, "0");
}

export function formatFrameTimestamp(seconds: number): string {
  const totalMilliseconds = Math.max(0, Math.round(seconds * 1000));
  const hours = Math.floor(totalMilliseconds / 3_600_000);
  const minutes = Math.floor((totalMilliseconds % 3_600_000) / 60_000);
  const wholeSeconds = Math.floor((totalMilliseconds % 60_000) / 1000);
  const milliseconds = totalMilliseconds % 1000;
  return `${pad(hours)}-${pad(minutes)}-${pad(wholeSeconds)}-${pad(milliseconds, 3)}`;
}

export function formatFramePlaybackTime(seconds: number): string {
  const timestamp = formatFrameTimestamp(seconds).replaceAll("-", ":");
  return `${timestamp.slice(0, -4)}.${timestamp.slice(-3)}`;
}

export function sanitizeExportBaseName(value: string): string {
  const printable = Array.from(value)
    .filter((character) => (character.codePointAt(0) ?? 0) >= 32)
    .join("");
  const sanitized = printable
    .replace(/[<>:"/\\|?*]/g, "-")
    .replace(/\s+/g, " ")
    .replace(/[. ]+$/g, "")
    .trim()
    .slice(0, 100);
  return sanitized || "video-frame";
}

export function buildFrameFileName(
  baseName: string,
  format: ImageFormat,
  seconds: number,
  includeTimestamp: boolean,
): string {
  const safeName = sanitizeExportBaseName(baseName);
  const timestamp = includeTimestamp ? `_${formatFrameTimestamp(seconds)}` : "";
  return `${safeName}${timestamp}.${EXTENSION_BY_FORMAT[format]}`;
}

// The browser cannot cancel native bitmap decoding or canvas encoding. Stop
// waiting on abort, but still dispose any bitmap delivered after cancellation.
function cancellable<T>(
  job: Promise<T>,
  signal?: AbortSignal,
  dispose?: (result: T) => void,
): Promise<T> {
  if (!signal) return job;
  return new Promise<T>((resolve, reject) => {
    const abort = () => reject(signal.reason);
    signal.addEventListener("abort", abort, { once: true });
    if (signal.aborted) abort();
    job.then(
      (value) => {
        signal.removeEventListener("abort", abort);
        if (signal.aborted) dispose?.(value);
        else resolve(value);
      },
      (error) => {
        signal.removeEventListener("abort", abort);
        reject(error);
      },
    );
  });
}

export async function canvasToBlob(
  canvas: HTMLCanvasElement,
  mimeType: string,
  quality: number,
  signal?: AbortSignal,
): Promise<Blob> {
  signal?.throwIfAborted();
  const blob = await cancellable(
    new Promise<Blob | null>((resolve) => {
      canvas.toBlob(resolve, mimeType, quality);
    }),
    signal,
  );
  signal?.throwIfAborted();
  if (!blob) throw new Error("当前浏览器无法生成所选图片格式。");
  if (blob.type && blob.type !== mimeType)
    throw new Error("当前浏览器不支持所选图片格式，请尝试其他格式。");
  return blob;
}

async function drawFrame(
  source: CanvasImageSource,
  width: number,
  height: number,
  mime: string,
  quality: number,
  signal?: AbortSignal,
) {
  signal?.throwIfAborted();
  const canvas = document.createElement("canvas");
  try {
    canvas.width = width;
    canvas.height = height;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("浏览器无法创建图片画布。");
    context.drawImage(source, 0, 0, width, height);
    return await canvasToBlob(canvas, mime, quality, signal);
  } finally {
    canvas.width = canvas.height = 0;
  }
}

function seekVideo(
  video: HTMLVideoElement,
  capturedAt: number,
  signal?: AbortSignal,
) {
  return new Promise<void>((resolve, reject) => {
    function cleanup() {
      clearTimeout(timeout);
      video.removeEventListener("seeked", handleSeeked);
      video.removeEventListener("error", handleError);
      video.removeEventListener("emptied", handleError);
      signal?.removeEventListener("abort", handleAbort);
    }
    function handleSeeked() {
      cleanup();
      resolve();
    }
    function handleError() {
      cleanup();
      reject(new Error("无法定位到所选视频时间点。"));
    }
    function handleAbort() {
      cleanup();
      reject(signal?.reason);
    }
    const timeout = setTimeout(() => {
      cleanup();
      reject(new Error("视频帧定位超时，请重新选择时间点。"));
    }, 15000);
    video.addEventListener("seeked", handleSeeked);
    video.addEventListener("error", handleError);
    video.addEventListener("emptied", handleError);
    signal?.addEventListener("abort", handleAbort, { once: true });
    try {
      video.currentTime = capturedAt;
    } catch (error) {
      cleanup();
      reject(error);
    }
  });
}

export async function captureVideoFrame(
  video: HTMLVideoElement,
  capturedAt = video.currentTime,
  signal?: AbortSignal,
): Promise<FrameSnapshot> {
  signal?.throwIfAborted();
  if (!Number.isFinite(capturedAt) || capturedAt < 0)
    throw new Error("视频时间点无效。");
  const source = video.currentSrc || video.src;
  const isReady = () =>
    !video.seeking &&
    video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA &&
    Math.abs(video.currentTime - capturedAt) <= 0.0005 &&
    (video.currentSrc || video.src) === source;
  video.pause();
  signal?.throwIfAborted();
  if (!isReady()) await seekVideo(video, capturedAt, signal);
  signal?.throwIfAborted();
  const { videoWidth: width, videoHeight: height } = video;
  if (!isReady() || !width || !height)
    throw new Error("当前视频帧尚未准备好，请稍后重试。");
  const blob = await drawFrame(video, width, height, "image/png", 1, signal);
  signal?.throwIfAborted();
  if (!isReady()) throw new Error("视频或时间点已变化，请重新选取。");
  return { blob, capturedAt, width, height };
}

export async function encodeFrameSnapshot(
  snapshot: FrameSnapshot,
  format: ImageFormat,
  quality: number,
  signal?: AbortSignal,
): Promise<Blob> {
  signal?.throwIfAborted();
  const mime = MIME_BY_FRAME_FORMAT[format];
  if (format === "png" && snapshot.blob.type === mime) return snapshot.blob;
  const draw = (source: CanvasImageSource) =>
    drawFrame(
      source,
      snapshot.width,
      snapshot.height,
      mime,
      quality / 100,
      signal,
    );
  if (typeof createImageBitmap === "function") {
    const bitmap = await cancellable(
      createImageBitmap(snapshot.blob),
      signal,
      (late) => late.close(),
    );
    try {
      return await draw(bitmap);
    } finally {
      bitmap.close();
    }
  }
  const image = new Image();
  const url = URL.createObjectURL(snapshot.blob);
  try {
    await cancellable(
      new Promise<void>((resolve, reject) => {
        image.onload = () => resolve();
        image.onerror = () => reject(new Error("导出帧预览无法读取。"));
        image.src = url;
      }),
      signal,
    );
    return await draw(image);
  } finally {
    image.onload = image.onerror = null;
    image.removeAttribute("src");
    URL.revokeObjectURL(url);
  }
}
