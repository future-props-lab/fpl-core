import { useEffect, useState } from "react";
import {
  observeApplicationVersion,
  currentApplicationVersion,
  subscribeApplicationData,
} from "./applicationUpdates";
export function ApplicationUpdateNotice({
  application,
  onRefresh,
  floating = false,
  pollInterval = 30000,
}: {
  application: string;
  onRefresh?: () => void;
  floating?: boolean;
  pollInterval?: number;
}) {
  const [version, setVersion] = useState<"available" | "required">();
  const [data, setData] = useState(false);
  useEffect(() => {
    const abort = new AbortController();
    const stop = observeApplicationVersion({
      application,
      interval: Math.max(1000, pollInterval),
      loaded: currentApplicationVersion(),
      fetchHtml: async () => {
        const response = await fetch(location.pathname, {
          cache: "no-store",
          credentials: "same-origin",
          signal: AbortSignal.any([abort.signal, AbortSignal.timeout(5000)]),
        });
        if (!response.ok) throw Error("unavailable");
        return response.text();
      },
      changed: () => setVersion((previous) => previous ?? "available"),
    });
    const stopData = subscribeApplicationData(application, () => setData(true));
    const legacy = (event: Event) => {
      const detail = (
        event as CustomEvent<{ service: string; required: boolean }>
      ).detail;
      if (detail?.service === application)
        setVersion((previous) =>
          detail.required || previous === "required" ? "required" : "available",
        );
    };
    window.addEventListener("future-props:application-update", legacy);
    return () => {
      abort.abort();
      stop();
      stopData();
      window.removeEventListener("future-props:application-update", legacy);
    };
  }, [application, pollInterval]);
  if (!version && !data) return null;
  const refresh =
    onRefresh ??
    (() => {
      const proceed = () => location.reload();
      if (
        window.dispatchEvent(
          new CustomEvent("future-props:before-navigation", {
            cancelable: true,
            detail: proceed,
          }),
        )
      )
        proceed();
    });
  return (
    <aside
      role="status"
      className="independent-update"
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between",
        flexWrap: "wrap",
        gap: 12,
        padding: "10px 16px",
        flex: "none",
        background: "var(--surface, #fff)",
        color: "var(--text, #222)",
        borderBottom: "1px solid var(--border, #ddd)",
        ...(floating
          ? {
              position: "fixed",
              top: 12,
              right: 12,
              zIndex: 10001,
              maxWidth: "min(560px, calc(100vw - 24px))",
              border: "1px solid var(--border, #ddd)",
              borderRadius: 10,
              boxShadow: "0 4px 20px #0002",
            }
          : {}),
      }}
    >
      <span style={{ fontSize: 12, lineHeight: 1.7 }}>
        {version === "required"
          ? "新版已就绪，请刷新后继续提交。当前草稿仍保留。"
          : version
            ? "新版已就绪，方便时刷新即可载入。"
            : "其他窗口更新了数据，刷新可查看最新内容。"}
      </span>
      <button type="button" className="btn small" onClick={refresh}>
        刷新页面
      </button>
    </aside>
  );
}
