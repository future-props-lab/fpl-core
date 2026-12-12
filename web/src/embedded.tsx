import { useEffect, useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  CoreOwnerAccess,
  type CoreProfile,
} from "@platform/auth/AccountAccess";
import { configureCorePlatform, type CorePlatform } from "@platform/embedded";
import { ApiError, fetchApiJson } from "@platform/api/client";
import { apiErrorMessage } from "@platform/api/errors";
import { coreProduct } from "@platform/embedded";
import { LoadingState } from "@shared/ui/LoadingState";
import { App } from "./App";
import { CoreWindowSession } from "./platform/CoreWindowSession";
import {
  HomeExtension,
  type CoreWorkspaceProps,
} from "./features/home/homeExtension";
export type {
  CoreHomeProps,
  CoreWorkspaceProps,
} from "./features/home/homeExtension";
import "@fpl/theme/base.css";
import "@app/styles.css";
import "./core.css";

/** Configure once before mounting in a product window. */
export { configureCorePlatform };
export type { CorePlatform };
export function CoreWorkspace({ home }: CoreWorkspaceProps = {}) {
  const [client] = useState(() => new QueryClient());
  const [identity, setIdentity] = useState<{
    account: CoreProfile;
    permissions: string[];
  } | null>(null);
  const [error, setError] = useState<{ message: string; expired: boolean } | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [signingIn, setSigningIn] = useState(false);
  const [signInError, setSignInError] = useState("");
  useEffect(() => {
    let cancelled = false;
    void fetchApiJson<{ account: CoreProfile; permissions: string[] }>(
      "/v1/identity/me",
    )
      .then((value) => { if (!cancelled) setIdentity(value); })
      .catch((e: unknown) => {
        if (!cancelled) setError({ message: apiErrorMessage(e), expired: e instanceof ApiError && e.status === 401 });
      });
    return () => { cancelled = true; };
  }, [attempt]);
  const signIn = async () => {
    setSigningIn(true);
    setSignInError("");
    try {
      const response = await fetch("/v1/app/login", { method: "POST", credentials: "same-origin" });
      if (!response.ok) throw new Error("暂时无法打开登录页，请稍后重试。");
      const result = await response.json();
      if (typeof result.url !== "string" || !result.url) throw new Error("登录地址不可用，请稍后重试。");
      window.location.assign(result.url);
    } catch (e) {
      setSignInError(apiErrorMessage(e));
      setSigningIn(false);
    }
  };
  if (error) return (
    <main className="auth-screen"><section className="auth-card">
      <h1>{coreProduct()?.name || "公共能力设置"}</h1>
      <p role="alert">{error.expired ? "登录已失效，请重新登录后继续。" : error.message}</p>
      {signInError && <p role="alert">{signInError}</p>}
      {error.expired && coreProduct() && <button className="btn primary" disabled={signingIn} onClick={() => void signIn()}>{signingIn ? "正在打开登录页…" : "重新登录"}</button>}
      <button className="btn" disabled={signingIn} onClick={() => { setError(null); setSignInError(""); setAttempt(value => value + 1); }}>重试连接</button>
    </section></main>
  );
  if (!identity) return <LoadingState label="正在打开公共能力设置…" variant="page" />;
  const content = (
    <QueryClientProvider client={client}>
      <CoreOwnerAccess
        profile={identity.account}
        permissions={identity.permissions}
      >
        <HomeExtension.Provider
          value={
            home
              ? {
                  home,
                  account: {
                    id: identity.account.id,
                    permissions: identity.permissions,
                  },
                }
              : null
          }
        >
          <App />
        </HomeExtension.Provider>
      </CoreOwnerAccess>
    </QueryClientProvider>
  );
  return <CoreWindowSession owner={identity.account.id}>{content}</CoreWindowSession>;
}

export { WorkshopHomeRecent } from "./features/home/WorkshopHomeRecent";
export type { WorkshopHomeRecentProps } from "./features/home/WorkshopHomeRecent";
export { WorkshopHomeFrame } from "./features/home/WorkshopHomeFrame";
export type { WorkshopHomeFrameProps } from "./features/home/WorkshopHomeFrame";

// Embedding hosts can share lifecycle adapters without a second runtime entry.
export {ApplicationUpdateNotice,withEditorRequest,addApplicationBuild,observeApplicationBuild} from "./shared/lifecycle";
export { ProviderIcon } from "./shared/ui/ProviderIcon";
