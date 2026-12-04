import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";

/** The application owns authentication and transport; the UI owns only disposable object URLs. */
export type AssistantMediaPort = {
  readBlob: (path: string, options: { signal: AbortSignal }) => Promise<Blob>;
};
const Media = createContext<AssistantMediaPort | null>(null);
export function AssistantMediaProvider({
  port,
  children,
}: {
  port: AssistantMediaPort;
  children: ReactNode;
}) {
  return <Media.Provider value={port}>{children}</Media.Provider>;
}

export function useVisibleApiBlobUrl(
  path: string | null,
  {
    active = false,
    fallbackMimeType,
  }: { active?: boolean; fallbackMimeType?: string } = {},
) {
  const port = useContext(Media);
  const ref = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(false);
  const [record, setRecord] = useState<{
    path: string;
    port: AssistantMediaPort;
    url: string;
    error: Error | null;
  } | null>(null);
  useEffect(() => {
    if (!ref.current) return;
    if (!globalThis.IntersectionObserver) {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "120px" },
    );
    observer.observe(ref.current);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    if (!path || (!visible && !active)) return;
    if (!port)
      throw new Error(
        "AssistantMediaProvider is required for authenticated media",
      );
    const controller = new AbortController();
    let objectUrl = "";
    setRecord(null);
    void port
      .readBlob(path, { signal: controller.signal })
      .then((blob) => {
        if (controller.signal.aborted) return;
        const media =
          fallbackMimeType &&
          (!blob.type || blob.type === "application/octet-stream")
            ? blob.slice(0, blob.size, fallbackMimeType)
            : blob;
        objectUrl = URL.createObjectURL(media);
        setRecord({ path, port, url: objectUrl, error: null });
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setRecord({
            path,
            port,
            url: "",
            error: error instanceof Error ? error : new Error("文件读取失败"),
          });
      });
    return () => {
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [path, visible, active, fallbackMimeType, port]);
  const value = record?.path === path && record?.port === port ? record : null;
  return { ref, visible, url: value?.url ?? "", error: value?.error ?? null };
}
