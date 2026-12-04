import { useEffect, useState } from "react";
import type { FileBrowserAdapter, FileBrowserItem } from "./fileBrowserTypes";

/** A lease is scoped to one adapter/item and released even when its result arrives after cancellation. */
export function useFileBrowserMedia(
  adapter: FileBrowserAdapter,
  item: FileBrowserItem,
  purpose: "thumbnail" | "preview",
  active = true,
) {
  const [record, setRecord] = useState<{
    adapter: FileBrowserAdapter;
    item: FileBrowserItem;
    url: string;
    error: Error | null;
  } | null>(null);
  useEffect(() => {
    if (!adapter.resolveMedia || !active) return;
    const controller = new AbortController();
    let dispose: (() => void) | undefined;
    setRecord(null);
    void adapter
      .resolveMedia(item, purpose, controller.signal)
      .then((lease) => {
        if (controller.signal.aborted) {
          lease.dispose?.();
          return;
        }
        dispose = lease.dispose;
        setRecord({ adapter, item, url: lease.url, error: null });
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setRecord({
            adapter,
            item,
            url: "",
            error: error instanceof Error ? error : new Error(String(error)),
          });
      });
    return () => {
      controller.abort();
      dispose?.();
    };
  }, [adapter, item, purpose, active]);
  if (!active) return { url: "", error: null };
  if (!adapter.resolveMedia)
    return {
      url:
        (purpose === "thumbnail" ? item.thumbnailUrl : item.contentUrl) ||
        item.contentUrl ||
        "",
      error: null,
    };
  return record?.adapter === adapter && record.item === item
    ? record
    : { url: "", error: null };
}
