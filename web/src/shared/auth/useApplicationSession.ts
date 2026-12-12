import { useEffect, useRef, useState } from "react";
import { withClosedEditorSession } from "../lifecycle/closeSession";
import { editorSessionScope } from "../lifecycle/EditorSessionProvider";
import {
  applicationLoginURL,
  rememberApplicationReturn,
  consumeApplicationReturn,
  browserApplicationNavigation,
  type ApplicationNavigationPort,
} from "./navigation";

export type ApplicationIdentity = { user: { id: string } };
export type ApplicationAuthRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;
export type ApplicationSessionOptions = {
  application: string;
  entryPath: string;
  expiredEvent: string;
  permissionsEvent?: string;
  request: ApplicationAuthRequest;
  identityChanged?: () => void;
  navigation?: ApplicationNavigationPort;
};
const message = (error: unknown) =>
  error instanceof Error ? error.message : "连接失败，请重试。";
async function checked(
  request: ApplicationAuthRequest,
  path: string,
  init?: RequestInit,
) {
  const response = await request(path, init);
  if (!response.ok)
    throw Object.assign(
      new Error(
        response.status === 401
          ? "请使用 Core 账号登录。"
          : "应用会话尚未确认，请重试。",
      ),
      { status: response.status },
    );
  return response;
}
async function exchange(options: ApplicationSessionOptions) {
  const fragment = new URLSearchParams(location.hash.slice(1)),
    ticket = fragment.get("code");
  if (!ticket) return false;
  // Remove the one-time code before I/O; StrictMode attaches to the same pending exchange.
  history.replaceState(null, "", location.pathname + location.search);
  await checked(options.request, "/v1/app/session", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ticket, state: fragment.get("state") }),
  });
  return true;
}

/** One hook owns one app document; identity and write headers remain app-supplied ports. */
export function useApplicationSession<T extends ApplicationIdentity>(
  options: ApplicationSessionOptions,
) {
  const [{ me, boundScope }, setIdentity] = useState<{
      me: T | null;
      boundScope: number;
    }>({
      me: null,
      boundScope: 0,
    }),
    [checking, setChecking] = useState(true),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const identity = useRef<T | null>(null),
    // The owner id alone cannot distinguish an old A from a later A after A → B → A.
    scope = useRef(0),
    signingIn = useRef(false),
    signingOut = useRef<Promise<void> | null>(null),
    onChanged = useRef(options.identityChanged);
  onChanged.current = options.identityChanged;
  const commit = (value: T | null) => {
    if (identity.current?.user.id !== value?.user.id) {
      scope.current++;
      onChanged.current?.();
    }
    identity.current = value;
    setIdentity({ me: value, boundScope: scope.current });
    if (value) setChecking(false);
  };
  const epoch = useRef(0),
    mounted = useRef(false);
  const initialization = useRef<{
    application: string;
    request: ApplicationAuthRequest;
    promise: Promise<boolean>;
  } | null>(null);
  const scopeMatches =
    initialization.current?.application === options.application &&
    initialization.current.request === options.request;
  const read = async (signal?: AbortSignal) => {
    const value = (await (
      await checked(options.request, "/v1/auth/me", {
        credentials: "same-origin",
        signal,
      })
    ).json()) as T;
    if (!value?.user?.id || typeof value.user.id !== "string")
      throw new Error("应用身份响应无效。");
    return value;
  };
  const active = () =>
    mounted.current && scopeMatches && boundScope === scope.current;
  const expire = () => {
    epoch.current++;
    scope.current++;
    signingIn.current = false;
    signingOut.current = null;
    setBusy(false);
    commit(null);
    setChecking(false);
    setError("登录已失效，请重新通过 Core 登录。");
  };
  // Focus follows the current owner. A callback handed to a child is bound to its owner.
  const refreshCurrent = async () => {
    if (signingOut.current || signingIn.current || !identity.current) return;
    const generation = ++epoch.current;
    try {
      const value = await read();
      if (mounted.current && epoch.current === generation) commit(value);
    } catch (reason) {
      if (
        mounted.current &&
        epoch.current === generation &&
        reason &&
        typeof reason === "object" &&
        "status" in reason &&
        reason.status === 401
      ) {
        expire();
      }
      throw reason;
    }
  };
  useEffect(() => {
    mounted.current = true;
    const generation = ++epoch.current,
      abort = new AbortController();
    signingIn.current = false;
    signingOut.current = null;
    setBusy(false);
    if (
      initialization.current?.application !== options.application ||
      initialization.current.request !== options.request
    ) {
      scope.current++;
      commit(null);
      setChecking(true);
      setError("");
      initialization.current = {
        application: options.application,
        request: options.request,
        promise: exchange(options),
      };
    }
    const current = () => mounted.current && generation === epoch.current;
    let leaving = false;
    window.addEventListener(options.expiredEvent, expire);
    const focus = () => {
      void refreshCurrent().catch(() => {});
    };
    window.addEventListener("focus", focus);
    if (options.permissionsEvent)
      window.addEventListener(options.permissionsEvent, focus);
    void initialization.current.promise
      .then((exchanged) => {
        if (!current()) return;
        if (exchanged) {
          const target = consumeApplicationReturn(
            options.application,
            options.entryPath,
          );
          leaving =
            (options.navigation || browserApplicationNavigation).returnTo(
              target,
            ) === "reload";
          if (leaving) return;
        }
        return read(abort.signal);
      })
      .then((value) => {
        if (current() && value) {
          commit(value);
          setError("");
        }
      })
      .catch((reason) => {
        if (current()) setError(message(reason));
      })
      .finally(() => {
        if (current() && !leaving) setChecking(false);
      });
    return () => {
      mounted.current = false;
      epoch.current++;
      abort.abort();
      window.removeEventListener(options.expiredEvent, expire);
      window.removeEventListener("focus", focus);
      if (options.permissionsEvent)
        window.removeEventListener(options.permissionsEvent, focus);
    };
  }, [
    options.application,
    options.request,
    options.expiredEvent,
    options.permissionsEvent,
    options.entryPath,
    options.navigation,
  ]);
  const signIn = async () => {
    if (!active() || checking || signingIn.current || signingOut.current || me)
      return;
    signingIn.current = true;
    const generation = ++epoch.current;
    setBusy(true);
    setError("");
    rememberApplicationReturn(options.application, options.entryPath);
    try {
      const result = await (
        await checked(options.request, "/v1/app/login", { method: "POST" })
      ).json();
      if (!mounted.current || epoch.current !== generation) return;
      (options.navigation || browserApplicationNavigation).signIn(
        applicationLoginURL(result.url),
      );
    } catch (reason) {
      if (mounted.current && epoch.current === generation)
        setError(message(reason));
    } finally {
      if (mounted.current && epoch.current === generation) {
        signingIn.current = false;
        setBusy(false);
      }
    }
  };
  const refresh = async () => {
    if (active()) await refreshCurrent();
  };
  const logout = async () => {
    if (!active() || !me) return;
    if (signingOut.current) return signingOut.current;
    const generation = ++epoch.current;
    const current = () => active() && generation === epoch.current;
    // Publish the pending action before a synchronous close listener can re-enter.
    const pending = Promise.resolve().then(async () => {
      if (!current()) return;
      await withClosedEditorSession(
        editorSessionScope(options.application, me.user.id),
        async () => {
          if (!current()) return;
          await checked(options.request, "/v1/auth/logout", { method: "POST" });
          if (current()) {
            commit(null);
            setError("");
          }
        },
      );
    });
    signingOut.current = pending;
    try {
      await pending;
    } finally {
      if (signingOut.current === pending) signingOut.current = null;
    }
  };
  return {
    me: scopeMatches ? me : null,
    checking: scopeMatches ? checking : true,
    error: scopeMatches ? error : "",
    busy,
    refresh,
    signIn,
    logout,
  };
}
