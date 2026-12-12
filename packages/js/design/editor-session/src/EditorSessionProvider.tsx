import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { EditorSaveRegistry, type EditorSave } from "./saveRegistry";
import {
  EditorSessionController,
  type EditorConnectionState,
} from "./sessionController";
import { browserEditorInteraction } from "./browserInteraction";
import {
  editorSessionIdentity,
  retireEditorSessionIdentity,
  pendingEditorSessionCloses,
  confirmEditorSessionClose,
} from "./sessionIdentity";
import { registerEditorSessionClose } from "./closeSession";
import { registerEditorRequests } from "./editorRequest";
import type { EditorSessionPort } from "./sessionPort";

const SaveContext = createContext<EditorSaveRegistry | null>(null);
export function editorSessionScope(application: string, owner: string) {
  return JSON.stringify([application, owner]);
}

export type EditorSessionProviderProps = {
  application: string;
  scope: string;
  port: EditorSessionPort;
  children: ReactNode;
  connecting?: ReactNode;
  /** A desktop host can supply its persistent, independent window identity. */
  identity?: (serviceScope: string, renew: boolean) => string;
};
export function EditorSessionProvider(props: EditorSessionProviderProps) {
  return <ScopedEditorSession key={props.scope} {...props} />;
}
function ScopedEditorSession({
  application,
  scope,
  port,
  children,
  connecting,
  identity,
}: EditorSessionProviderProps) {
  const registry = useMemo(() => new EditorSaveRegistry(), []);
  // An animation frame may run before React cleans up a saved editor's
  // beforeunload effect. Wait for a passive effect in this same React root.
  const sequence = useRef(0);
  const pending = useRef(new Map<number, () => void>());
  const [ticket, setTicket] = useState(0);
  useEffect(() => {
    for (const [id, complete] of pending.current) {
      if (id <= ticket) complete();
    }
  }, [ticket]);
  const [state, setState] = useState<EditorConnectionState>({
    connected: false,
    phase: "idle",
    error: "",
  });
  useEffect(() => {
    const controller = new EditorSessionController({
      application,
      registry,
      port,
      identity:
        identity ||
        ((service, renew) => editorSessionIdentity(scope, service, renew)),
      retire: identity
        ? undefined
        : (service, id) => retireEditorSessionIdentity(scope, service, id),
      pendingCloses: identity ? undefined
        : (service) => pendingEditorSessionCloses(scope, service),
      confirmClose: identity ? undefined
        : (service, id) => confirmEditorSessionClose(scope, service, id),
      interaction: browserEditorInteraction(),
      committed: (signal) => new Promise<void>((resolve, reject) => {
        signal.throwIfAborted();
        const id = ++sequence.current;
        const cancel = () => {
          pending.current.delete(id);
          reject(signal.reason);
        };
        pending.current.set(id, () => {
          pending.current.delete(id);
          signal.removeEventListener("abort", cancel);
          resolve();
        });
        signal.addEventListener("abort", cancel, { once: true });
        setTicket(id);
      }),
      changed: setState,
      releaseIdleLeases: false,
    });
    const unregisterRequests = registerEditorRequests(application, () =>
      controller.beginRequest(),
    );
    const unregister = registerEditorSessionClose(scope, (discard) =>
      controller.close(discard),
    );
    const hide = () => controller.pageHide();
    const show = () => {
      void controller.pageShow();
    };
    window.addEventListener("pagehide", hide);
    window.addEventListener("pageshow", show);
    controller.start();
    return () => {
      unregister();
      unregisterRequests();
      window.removeEventListener("pagehide", hide);
      window.removeEventListener("pageshow", show);
      controller.dispose();
    };
  }, [application, scope, port, identity, registry]);
  const hasConnected = useRef(false);
  if (state.connected) hasConnected.current = true;
  const message =
    state.error ||
    (state.phase === "saving"
      ? "正在保存当前窗口，请稍候…"
      : state.phase === "ready" || state.phase === "stopping"
        ? "已保存，正在停止应用…"
        : state.phase === "blocked"
          ? "保存尚未完成，请处理草稿并在服务管理中恢复运行。"
          : "");
  return (
    <SaveContext.Provider value={registry}>
      {hasConnected.current
        ? children
        : connecting || <p role="status">正在连接编辑会话…</p>}
      {message &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            role={state.error ? "alert" : "status"}
            aria-live="polite"
            style={{
              position: "fixed",
              bottom: 16,
              right: 16,
              maxWidth: "min(460px, calc(100vw - 32px))",
              padding: "12px 16px",
              borderRadius: 10,
              background: "var(--surface, #fff)",
              color: "var(--text, #222)",
              border: "1px solid var(--border, #ddd)",
              zIndex: 10000,
            }}
          >
            {message}
          </div>,
          document.body,
        )}
    </SaveContext.Provider>
  );
}

/** App hooks supply their real persistence queues; the shared layer never guesses document fields. */
export function useEditorSave(save: EditorSave, enabled = true) {
  const registry = useContext(SaveContext);
  const current = useRef(save);
  current.current = save;
  useEffect(
    () =>
      enabled
        ? registry?.register((signal) => current.current(signal))
        : undefined,
    [registry, enabled],
  );
}
/** Loading/recovery UI cannot be acknowledged as an already saved document. */
export function EditorSavePending({
  children,
  message = "页面仍在加载或恢复，请稍后再停止应用。",
}: {
  children: ReactNode;
  message?: string;
}) {
  useEditorSave(async () => {
    throw new Error(message);
  });
  return <>{children}</>;
}
