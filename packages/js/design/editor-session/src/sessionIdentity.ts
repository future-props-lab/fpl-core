const memory = new Map<string, string>();
const active = new Map<string, { id: string; token: symbol }>();
const pending = new Map<string, string[]>();
const closeKey = (scope: string, service: string) =>
  "fpl-editor-closed:" + JSON.stringify([scope, service]);

/** Only IDs retired after a confirmed local save enter this recovery queue. */
export function pendingEditorSessionCloses(scope: string, service: string) {
  const key = closeKey(scope, service);
  if (!pending.has(key)) {
    let ids: string[] = [];
    try {
      const stored: unknown = JSON.parse(sessionStorage.getItem(key) || "[]");
      if (Array.isArray(stored))
        ids = stored.filter((id): id is string =>
          typeof id === "string" && /^[a-f0-9-]{36}$/.test(id));
    } catch { /* A restricted browser retains the document's recovery queue. */ }
    pending.set(key, ids);
  }
  return [...pending.get(key)!];
}
function storeCloses(scope: string, service: string, ids: string[]) {
  const key = closeKey(scope, service);
  pending.set(key, ids);
  try {
    if (ids.length) sessionStorage.setItem(key, JSON.stringify(ids));
    else sessionStorage.removeItem(key);
  } catch { /* Keep the in-memory proof until this document ends. */ }
}
export function confirmEditorSessionClose(scope: string, service: string, id: string) {
  storeCloses(scope, service,
    pendingEditorSessionCloses(scope, service).filter((value) => value !== id));
}

/** Reloads recover the tab identity; account, application and service roots are separate. */
export function editorSessionIdentity(
  scope: string,
  service: string,
  renew = false,
) {
  const key = "fpl-editor-session:" + JSON.stringify([scope, service]);
  if (!renew && memory.has(key)) return memory.get(key)!;
  let id: string | null = null;
  try {
    if (!renew) id = sessionStorage.getItem(key);
  } catch {
    /* Restricted browser storage uses the document lifetime. */
  }
  if (!id || !/^[a-f0-9-]{36}$/.test(id)) id = crypto.randomUUID();
  memory.set(key, id);
  try {
    sessionStorage.setItem(key, id);
  } catch {
    /* The current document still owns its lease. */
  }
  return id;
}

export function bindEditorSessionIdentity(application: string, id: string) {
  const token = Symbol();
  active.set(application, { id, token });
  return () => {
    if (active.get(application)?.token === token) active.delete(application);
  };
}
/** API adapters use only the currently registered application's window identity. */
export function getEditorSessionId(application: string) {
  return active.get(application)?.id;
}

/** A closed/uncertain lease must never be reused by this tab. */
export function retireEditorSessionIdentity(
  scope: string,
  service: string,
  id: string,
) {
  storeCloses(scope, service,
    [...new Set([...pendingEditorSessionCloses(scope, service), id])]);
  const key = "fpl-editor-session:" + JSON.stringify([scope, service]);
  if (memory.get(key) === id) memory.delete(key);
  try {
    if (sessionStorage.getItem(key) === id) sessionStorage.removeItem(key);
  } catch {
    /* Storage can be unavailable. */
  }
}
