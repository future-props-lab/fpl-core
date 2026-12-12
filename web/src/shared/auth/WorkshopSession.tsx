import {
  createContext,
  useContext,
  type ComponentType,
  type ReactNode,
} from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  createEditorSessionPort,
  EditorSessionProvider,
  editorSessionScope,
  type EditorBrowserRequest,
} from "../lifecycle";
import {
  AUTH_REQUIRED_EVENT,
  PERMISSIONS_CHANGED_EVENT,
} from "./sessionHeaders";
import { AccountAccessProvider } from "./AccountAccess";
import {
  useApplicationSession,
  type ApplicationIdentity,
} from "./useApplicationSession";

export type WorkshopSession<Me> = {
  me: Me;
  refresh: () => Promise<void>;
  logout: () => Promise<void>;
};

type WorkshopIdentity = ApplicationIdentity & {
  permission_keys?: readonly string[] | null;
};

type WorkshopAuthOptions = {
  application: string;
  entryPath: string;
  title: string;
  expiredEvent?: string;
  permissionsEvent?: string;
  applySessionHeaders: (request: Request) => Request;
  editor: { request: EditorBrowserRequest; legacySupport?: boolean };
  LoadingState: ComponentType<{ label: string; variant: "page" }>;
};

/** Bind once per host. A scope change resets the query cache and the mounted editor. */
export function createWorkshopAuthGate<Me extends WorkshopIdentity>({
  application,
  entryPath,
  title,
  expiredEvent = AUTH_REQUIRED_EVENT,
  permissionsEvent = PERMISSIONS_CHANGED_EVENT,
  applySessionHeaders,
  editor,
  LoadingState,
}: WorkshopAuthOptions) {
  const Session = createContext<WorkshopSession<Me> | null>(null);
  const port = createEditorSessionPort({ ...editor, application });
  const request = (path: string, init?: RequestInit) =>
    fetch(
      applySessionHeaders(
        new Request(new URL(path, location.origin), {
          ...init,
          credentials: "same-origin",
        }),
      ),
    );

  function useStudioSession() {
    const value = useContext(Session);
    if (!value)
      throw new Error("useStudioSession must be used inside StudioAuthGate");
    return value;
  }

  function StudioAuthGate({ children }: { children: ReactNode }) {
    const client = useQueryClient();
    const session = useApplicationSession<Me>({
      application,
      entryPath,
      expiredEvent,
      permissionsEvent,
      request,
      identityChanged: () => client.clear(),
    });
    if (session.checking)
      return <LoadingState label="正在连接应用…" variant="page" />;
    const me = session.me;
    if (!me)
      return (
        <main className="auth-screen">
          <section className="auth-card">
            <h1>{title}</h1>
            <p role="status">{session.error}</p>
            <button
              className="btn primary"
              disabled={session.busy}
              onClick={() => void session.signIn()}
            >
              {session.busy ? "正在连接 Core…" : "使用 Core 账号登录"}
            </button>
          </section>
        </main>
      );
    return (
      <Session.Provider
        key={me.user.id}
        value={{ me, refresh: session.refresh, logout: session.logout }}
      >
        <AccountAccessProvider
          userId={me.user.id}
          permissions={me.permission_keys ?? []}
        >
          <EditorSessionProvider
            application={application}
            scope={editorSessionScope(application, me.user.id)}
            port={port}
          >
            {children}
          </EditorSessionProvider>
        </AccountAccessProvider>
      </Session.Provider>
    );
  }
  return { StudioAuthGate, useStudioSession };
}
