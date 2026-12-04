import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useAccountId } from "@platform/auth/AccountAccess";
import { coreProduct } from "@platform/embedded";
import { apiErrorMessage } from "@platform/api/errors";
import {
  applicationPluginStatus,
  pairApplicationPlugin,
  revokeApplicationPlugin,
} from "./applicationPluginApi";
import "./application-plugin.css";

/** Providers declare pairing support; older applications keep their own connection flow. */
export function ApplicationPluginConnection({
  canManage,
}: {
  canManage: boolean;
}) {
  const [supported, setSupported] = useState<boolean | null>(null);
  const [capabilityError, setCapabilityError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    void fetch("/ready", {
      signal: controller.signal,
      credentials: "same-origin",
    })
      .then(async (response) => {
        if (!response.ok) throw new Error("应用暂未就绪，请稍后重试。");
        const ready = await response.json();
        setSupported(
          Array.isArray(ready.capabilities) &&
            ready.capabilities.includes("dsh-plugin-pairing"),
        );
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setCapabilityError(apiErrorMessage(error));
      });
    return () => controller.abort();
  }, []);
  if (capabilityError) return <p role="alert">{capabilityError}</p>;
  if (supported === null) return <p role="status">正在检查应用连接能力…</p>;
  if (!supported)
    return (
      <p role="status">
        此版本尚未提供独立 DSH 插件授权，请使用应用原有的连接设置。
      </p>
    );
  return <ApplicationPluginCard canManage={canManage} />;
}

function ApplicationPluginCard({ canManage }: { canManage: boolean }) {
  const cache = useQueryClient();
  const account = useAccountId();
  const key = ["application-plugin", location.origin, account];
  const query = useQuery({ queryKey: key, queryFn: applicationPluginStatus });
  const [readOnly, setReadOnly] = useState(false),
    [pending, setPending] = useState(false),
    [error, setError] = useState("");
  const change = async (action: "pair" | "revoke") => {
    setPending(true);
    setError("");
    try {
      if (action === "pair")
        cache.setQueryData(key, await pairApplicationPlugin(readOnly));
      else {
        await revokeApplicationPlugin();
        cache.setQueryData(key, { connected: false });
      }
    } catch (caught) {
      setError(apiErrorMessage(caught));
    } finally {
      setPending(false);
    }
  };
  return (
    <section
      className="application-plugin-card"
      aria-label="本应用 DSH 插件连接"
    >
      <h2>连接 {coreProduct()?.name} 的 DSH 插件</h2>
      <p>
        授权仅供本应用插件访问当前账号的项目和素材。凭据保存在应用本机私有目录中。
      </p>
      <p role="status">
        {query.isPending
          ? "正在读取授权…"
          : query.isError
            ? "无法读取当前授权"
            : query.data?.connected
              ? `已授权 · ${query.data.read_only ? "只读" : "读写"}`
              : "尚未授权"}
      </p>
      {query.data?.connected && (
        <p>重新授权会使旧凭据失效；撤销连接后应用和已提交任务继续运行。</p>
      )}
      {canManage && (
        <>
          <label>
            <input
              type="checkbox"
              checked={readOnly}
              onChange={(event) => setReadOnly(event.target.checked)}
              disabled={pending}
            />
            仅允许读取项目和素材
          </label>
          <div className="application-plugin-actions">
            <button
              className="btn primary"
              disabled={pending || query.isPending || query.isError}
              onClick={() => void change("pair")}
            >
              {query.data?.connected ? "重新授权插件" : "授权插件连接"}
            </button>
            {query.data?.connected && (
              <button
                className="btn"
                disabled={pending}
                onClick={() => void change("revoke")}
              >
                撤销插件连接
              </button>
            )}
          </div>
        </>
      )}
      {error && <p role="alert">{error}</p>}
      {query.isError && (
        <button className="btn" onClick={() => void query.refetch()}>
          重试读取
        </button>
      )}
    </section>
  );
}
