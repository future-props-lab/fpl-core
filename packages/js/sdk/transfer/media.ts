import { useEffect, useReducer, useRef, useState } from "react";
import type { TransferOptions, TransferProgress } from "./index.ts";

export type BlobSource = {
  readBlob: (
    path: string,
    options: { signal: AbortSignal } & TransferOptions,
  ) => Promise<Blob>;
  subscribeReady?: (notify: () => void) => () => void;
};

export type ApiBlobUrlState = {
  url: string;
  loading: boolean;
  error: Error | null;
  mimeType?: string;
  progress?: TransferProgress;
};

const empty: ApiBlobUrlState = {
  url: "",
  loading: false,
  error: null,
  mimeType: "",
};
type Path = string | null | undefined;
type PreviewOptions = { active?: boolean; fallbackMimeType?: string };

function useBlobUrl(
  source: BlobSource | null,
  path: Path,
  fallbackMimeType?: string,
): ApiBlobUrlState {
  const [attempt, retry] = useReducer((n: number) => n + 1, 0);
  const [record, setRecord] = useState<{
    path: Path;
    source: BlobSource;
    fallbackMimeType?: string;
    value: ApiBlobUrlState;
  } | null>(null);

  useEffect(() => {
    if (!source || !path) {
      setRecord(null);
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    let objectUrl = "";
    let failed = false;
    let becameReady = false;
    const setState = (value: ApiBlobUrlState) =>
      setRecord({ path, source, fallbackMimeType, value });
    // A readiness event only retries a failed read. A pending read may fail
    // after that event; a healthy media element must keep its playback URL.
    const unsubscribe = source.subscribeReady?.(() => {
      becameReady = true;
      if (failed && !signal.aborted) retry();
    });
    const loading = { ...empty, loading: true };
    setState(loading);
    async function load(port: BlobSource, url: string) {
      try {
        const blob = await port.readBlob(url, {
          signal,
          onProgress: (progress) => {
            if (!signal.aborted) setState({ ...loading, progress });
          },
        });
        if (signal.aborted) return;
        const media =
          fallbackMimeType &&
          (!blob.type || blob.type === "application/octet-stream")
            ? blob.slice(0, blob.size, fallbackMimeType)
            : blob;
        objectUrl = URL.createObjectURL(media);
        setState({
          url: objectUrl,
          loading: false,
          error: null,
          mimeType: media.type,
        });
      } catch (error) {
        if (signal.aborted) return;
        failed = true;
        if (becameReady) retry();
        else
          setState({
            ...empty,
            error: error instanceof Error ? error : new Error("文件读取失败"),
          });
      }
    }
    void load(source, path);
    return () => {
      controller.abort();
      unsubscribe?.();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [path, source, fallbackMimeType, attempt]);
  return record &&
    record.source === source &&
    record.path === path &&
    record.fallbackMimeType === fallbackMimeType
    ? record.value
    : { ...empty, loading: Boolean(path && source) };
}

/** Pass the current context port directly; changing owners invalidates old URLs. */
export function useVisibleBlobUrl(
  source: BlobSource | null,
  path: Path,
  { active = false, fallbackMimeType }: PreviewOptions = {},
) {
  const ref = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const target = ref.current;
    if (!target) return;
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
    observer.observe(target);
    return () => observer.disconnect();
  }, []);
  const media = useBlobUrl(
    source,
    visible || active ? path : null,
    fallbackMimeType,
  );
  return { ref, visible, ...media };
}

/** Bind once for a workshop whose authenticated reader is stable. */
export function createBlobHooks(source: BlobSource) {
  return {
    useApiBlobUrl(path: Path, fallbackMimeType?: string) {
      return useBlobUrl(source, path, fallbackMimeType);
    },
    useVisibleApiBlobUrl(path: Path, options?: PreviewOptions) {
      return useVisibleBlobUrl(source, path, options);
    },
  };
}
