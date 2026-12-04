import { useFileBrowserMedia } from "./useFileBrowserMedia";
import { useState, useRef, useEffect, type ReactNode } from "react";
import {
  MoreHorizontal,
  Folder,
  Music,
  Video,
  FileText,
  X,
  Download,
} from "lucide-react";
import type { FileBrowserAdapter, FileBrowserItem } from "./fileBrowserTypes";
import { kindNames, sizeLabel } from "./fileBrowserPresentation";
export function BrowserMenu({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  const root = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node))
        root.current?.removeAttribute("open");
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, []);
  return (
    <details
      ref={root}
      className="browser-menu"
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          event.stopPropagation();
          root.current?.removeAttribute("open");
          root.current?.querySelector("summary")?.focus();
        }
        if (["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) {
          event.preventDefault();
          root.current?.setAttribute("open", "");
          const items = Array.from(
            root.current?.querySelectorAll<HTMLElement>(
              '[role="menuitem"]:not(:disabled)',
            ) || [],
          );
          const index = items.indexOf(document.activeElement as HTMLElement);
          items[
            event.key === "Home"
              ? 0
              : event.key === "End"
                ? items.length - 1
                : (index + (event.key === "ArrowUp" ? -1 : 1) + items.length) %
                  items.length
          ]?.focus();
        }
      }}
    >
      <summary aria-label={label} title={label}>
        <MoreHorizontal aria-hidden size={16} />
        <span>{label}</span>
      </summary>
      <div
        className="browser-menu-content"
        role="menu"
        aria-label={label}
        onClick={() => root.current?.removeAttribute("open")}
      >
        {children}
      </div>
    </details>
  );
}
export function BrowserThumbnail({
  item,
  adapter,
}: {
  item: FileBrowserItem;
  adapter: FileBrowserAdapter;
}) {
  const [failed, setFailed] = useState(false),
    [visible, setVisible] = useState(false);
  const root = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!globalThis.IntersectionObserver) {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "200px" },
    );
    if (root.current) observer.observe(root.current);
    return () => observer.disconnect();
  }, []);
  const media = useFileBrowserMedia(adapter, item, "thumbnail", visible);
  const Icon =
    item.type === "folder"
      ? Folder
      : item.kind === "audio"
        ? Music
        : item.kind === "video"
          ? Video
          : FileText;
  return (
    <span
      ref={root}
      className={`file-item-preview ${item.type === "folder" ? "folder" : ""}`}
    >
      {item.type === "file" &&
      visible &&
      !failed &&
      !media.error &&
      !!media.url &&
      (item.thumbnailUrl || item.kind === "image") ? (
        <img
          loading="lazy"
          src={media.url}
          alt=""
          onError={() => setFailed(true)}
        />
      ) : item.type === "file" &&
        item.kind === "video" &&
        visible &&
        !failed &&
        !media.error &&
        !!media.url ? (
        <video
          src={media.url + "#t=0.1"}
          muted
          preload="metadata"
          onError={() => setFailed(true)}
        />
      ) : (
        <Icon aria-hidden />
      )}
    </span>
  );
}
export function BrowserModal({
  title,
  close,
  children,
  className = "",
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  className?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null),
    trigger = useRef(document.activeElement as HTMLElement | null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => {
      dialog?.close();
      trigger.current?.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      className={`fpl-browser-dialog ${className}`}
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault();
        close();
      }}
    >
      <header>
        <strong>{title}</strong>
        <button type="button" aria-label={`关闭${title}`} onClick={close}>
          <X size={18} />
        </button>
      </header>
      {children}
    </dialog>
  );
}
export function BrowserPreview({
  adapter,
  item,
  close,
}: {
  adapter: FileBrowserAdapter;
  item: FileBrowserItem;
  close: () => void;
}) {
  const media = useFileBrowserMedia(
    adapter,
    item,
    "preview",
    ["image", "video", "audio"].includes(item.kind),
  );
  const [url, setUrl] = useState(""),
    [error, setError] = useState(""),
    [text, setText] = useState("");
  useEffect(() => {
    if (
      !["pdf", "text"].includes(item.kind) &&
      item.mimeType !== "image/svg+xml"
    )
      return;
    const controller = new AbortController();
    let owned = "";
    void (async () => {
      if (
        (item.kind === "pdf" || item.mimeType === "image/svg+xml") &&
        item.size > 32 * 1024 ** 2
      )
        throw Error("文件超过预览大小限制，请下载原件查看。");
      const response = await adapter.request(item.contentUrl!, {
        signal: controller.signal,
        ...(item.kind === "text"
          ? { headers: { Range: "bytes=0-204799" } }
          : {}),
      });
      if (!response.ok) throw Error(`预览读取失败（${response.status}）`);
      if (item.kind === "text") {
        const reader = response.body?.getReader();
        const chunks: Uint8Array[] = [];
        let length = 0;
        if (reader)
          try {
            while (length < 204800) {
              const { value, done } = await reader.read();
              if (done) break;
              const part = value.subarray(0, 204800 - length);
              chunks.push(part);
              length += part.length;
            }
          } finally {
            await reader.cancel();
          }
        const bytes = new Uint8Array(length);
        let offset = 0;
        chunks.forEach((chunk) => {
          bytes.set(chunk, offset);
          offset += chunk.length;
        });
        if (!controller.signal.aborted)
          setText(new TextDecoder().decode(bytes));
      } else {
        const blob = await response.blob();
        controller.signal.throwIfAborted();
        owned = URL.createObjectURL(new Blob([blob], { type: item.mimeType }));
        setUrl(owned);
      }
    })().catch((error) => {
      if (!controller.signal.aborted) setError(String(error));
    });
    return () => {
      controller.abort();
      if (owned) URL.revokeObjectURL(owned);
    };
  }, [adapter, item]);
  return (
    <BrowserModal
      title={item.name}
      close={close}
      className="fpl-browser-preview"
    >
      <div className="browser-preview-content">
        {error || media.error ? (
          <p role="alert">{error || media.error?.message}</p>
        ) : adapter.resolveMedia &&
          ["image", "video", "audio"].includes(item.kind) &&
          !media.url ? (
          <p role="status">正在读取预览…</p>
        ) : item.kind === "image" ? (
          <img
            src={item.mimeType === "image/svg+xml" ? url : media.url}
            alt={item.name}
            onError={() => setError("预览加载失败，可下载原件查看。")}
          />
        ) : item.kind === "video" ? (
          <video
            controls
            autoPlay={false}
            preload="metadata"
            src={media.url}
            onError={() => setError("预览加载失败，可下载原件查看。")}
          />
        ) : item.kind === "audio" ? (
          <audio
            controls
            preload="metadata"
            src={media.url}
            onError={() => setError("预览加载失败，可下载原件查看。")}
          />
        ) : item.kind === "pdf" ? (
          url ? (
            <iframe src={url} title={item.name} />
          ) : (
            <p role="status">正在读取预览…</p>
          )
        ) : item.kind === "text" ? (
          <>
            {item.size > 204800 && <p>仅预览前 200 KB。</p>}
            <pre>{text || "正在读取预览…"}</pre>
          </>
        ) : (
          <p>下载原件后查看完整内容。</p>
        )}
      </div>
      <footer>
        <span>
          {kindNames[item.kind]} · {sizeLabel(item.size)}
        </span>
        <a href={item.contentUrl} download={item.name}>
          <Download size={15} />
          下载原件
        </a>
      </footer>
    </BrowserModal>
  );
}
