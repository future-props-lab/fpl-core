import { CoreFirstAdmin } from "./features/accounts/CoreFirstAdmin";
import { CoreSignIn } from "./features/accounts/CoreSignIn";
import { SetupAuthorizationPage } from "./features/accounts/SetupAuthorizationPage";
import { authorizationReturn } from "./features/accounts/loginReturn";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import {
  CoreOwnerAccess,
  type CoreProfile,
} from "@platform/auth/AccountAccess";
import { requestApi, fetchApiJson, ApiError } from "@platform/api/client";
import { App } from "./App";
import { LoadingState } from "@shared/ui/LoadingState";
import "@shared/ui/theme.css";
import "@app/styles.css";
import "./core.css";

// Remove the private fragment once per document, before rendering or authentication requests.
const bootstrapProof = (() => {
  const fragment = new URLSearchParams(location.hash.slice(1)),
    token = fragment.get("bootstrap_token") || "";
  if (fragment.has("bootstrap_token"))
    history.replaceState(null, "", location.pathname + location.search);
  return token;
})();
const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } },
});
function Boot() {
  const [identity, setIdentity] = useState<{
    account: CoreProfile;
    permissions: string[];
  } | null>(null);
  const [ready, setReady] = useState(false),
    [error, setError] = useState("");
  const [signInRequired, setSignInRequired] = useState(false),
    [firstAdmin, setFirstAdmin] = useState(false);
  const [sourceAuthorization, setSourceAuthorization] = useState(false);
  const native = useRef(false);
  const connected = async () => {
    const current = await fetchApiJson<{
      account: CoreProfile;
      permissions: string[];
    }>("/v1/identity/me");
    const target =
      native.current && location.pathname === "/auth/login"
        ? authorizationReturn(
            new URLSearchParams(location.search).get("return_to"),
          )
        : null;
    if (target) {
      location.replace(target);
      return;
    }
    if (location.pathname === "/auth/login")
      history.replaceState(null, "", "/");
    setIdentity(current);
    setSignInRequired(false);
    setError("");
    setReady(true);
  };
  useEffect(() => {
    const fail = () => {
      setReady(false);
      setError("会话已失效，请重新连接。");
      if (native.current) setSignInRequired(true);
    };
    window.addEventListener("core:auth-required", fail);
    const start = async () => {
      const capability = await fetchApiJson<{ runtime?: string; mode?: string }>("/ready");
      native.current = capability.runtime === "go";
      setSourceAuthorization(capability.mode === "source-authorization");
      if (native.current) {
        const bootstrap = await fetchApiJson<{ needs_setup: boolean }>(
          "/v1/auth/bootstrap",
        );
        if (bootstrap.needs_setup) {
          setFirstAdmin(true);
          return;
        }
      }
      const ticket = new URLSearchParams(location.hash.slice(1)).get("ticket");
      if (ticket && !native.current) {
        history.replaceState(null, "", location.pathname + location.search);
        await requestApi("/v1/session", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ticket }),
        });
      }
      try {
        await fetchApiJson("/v1/identity/me");
      } catch (cause) {
        if (!(cause instanceof ApiError) || cause.status !== 401) throw cause;
        if (native.current) {
          setSignInRequired(true);
          return;
        }
        await requestApi("/v1/session/local", { method: "POST" });
      }
      await connected();
    };
    void start().catch((e) => setError(e.message));
    return () => window.removeEventListener("core:auth-required", fail);
  }, []);
  return ready && identity ? (
    <QueryClientProvider client={queryClient}>
      <CoreOwnerAccess
        profile={identity.account}
        permissions={identity.permissions}
      >
        {sourceAuthorization ? <main className="core-unlock">
          <p role="status">历史数据正在迁入，当前仅开放登录和应用连接授权。</p>
          {location.pathname === "/setup/authorize" ? <SetupAuthorizationPage preparingImport /> :
            <p>请从发起连接的应用打开授权链接。</p>}
        </main> : <App />}
      </CoreOwnerAccess>
    </QueryClientProvider>
  ) : (
    <main className="core-unlock">
      <h1>未来道具研究所</h1>
      {firstAdmin ? (
        <CoreFirstAdmin
          hasProof={Boolean(bootstrapProof)}
          create={async (input) => {
            try {
              await fetchApiJson("/v1/auth/bootstrap", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ token: bootstrapProof, ...input }),
              });
              history.replaceState(null, "", "/");
              setFirstAdmin(false);
              await connected();
            } catch (reason) {
              const state = await fetchApiJson<{ needs_setup: boolean }>(
                "/v1/auth/bootstrap",
              ).catch(() => null);
              if (state && !state.needs_setup) {
                setFirstAdmin(false);
                setSignInRequired(true);
                setError("账号创建结果需要核对，请使用已有账号登录。");
              }
              throw reason;
            }
          }}
        />
      ) : signInRequired ? (
        <CoreSignIn
          signIn={async (username, password) => {
            await fetchApiJson("/v1/identity/login", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ username, password }),
            });
            queryClient.clear();
            await connected();
          }}
        />
      ) : error ? (
        <p>{error}</p>
      ) : (
        <LoadingState label="正在连接本机服务…" variant="page" />
      )}
      {error && !signInRequired && (
        <p>
          <button className="btn primary" onClick={() => location.reload()}>
            重新连接本机
          </button>
        </p>
      )}
    </main>
  );
}
createRoot(document.getElementById("root")!).render(<Boot />);
