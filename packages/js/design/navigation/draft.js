import { useLayoutEffect, useRef, useState } from "react";
import { useNavigationProtection } from "./index.js";

export function useUnsavedNavigation({
  scope,
  dirty,
  busy,
  title,
  description,
}) {
  const protection = useNavigationProtection();
  const active = useRef(null);
  const status = useRef({ dirty, busy });
  const [attempt, setAttempt] = useState(null);

  useLayoutEffect(() => {
    status.current = { dirty, busy };
  }, [dirty, busy]);

  useLayoutEffect(() => {
    setAttempt(null);
    const unregister = protection?.register((resume) => {
      const { dirty, busy } = status.current;
      // Each callback belongs to exactly one attempt, even within one project.
      const next = dirty || busy ? { scope, resume } : null;
      active.current = next;
      setAttempt(next);
      return next !== null;
    });
    return () => {
      active.current = null;
      unregister?.();
    };
  }, [scope, protection]);

  useLayoutEffect(() => {
    if (!dirty && !busy) return;
    const unload = (event) => {
      if (protection?.allowsUnload()) return;
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", unload);
    return () => window.removeEventListener("beforeunload", unload);
  }, [protection, dirty, busy]);

  function finish(leave) {
    if (!attempt || active.current !== attempt) return;
    if (leave && (busy || status.current.busy)) return;
    active.current = null;
    setAttempt(null);
    if (leave) attempt.resume();
  }

  return {
    open: attempt !== null && attempt.scope === scope,
    title,
    description: busy
      ? "操作仍在进行，请等待结果确认后再离开。"
      : dirty
        ? description
        : "修改已保存，可以继续离开。",
    pending: busy,
    confirmLabel: dirty ? "放弃填写并继续" : "继续离开",
    cancelLabel: "留在此页",
    onCancel: () => finish(false),
    onConfirm: () => finish(true),
  };
}
