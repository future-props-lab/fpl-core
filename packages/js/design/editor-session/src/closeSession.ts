export type EditorSessionResume = () => Promise<void>;
const eventName = "fpl:close-editor-session";
type CloseRequest = {
  scope?: string;
  discard?: boolean;
  application?: string;
  pending: Promise<EditorSessionResume>[];
};

/** Sign-out waits for the current scope to save/close before revoking its cookie.
 * If sign-out fails, the returned operation restores the same editor lease. */
export async function closeEditorSession(
  scope: string,
): Promise<EditorSessionResume> {
  const request: CloseRequest = { scope, pending: [] };
  window.dispatchEvent(new CustomEvent(eventName, { detail: request }));
  const results = await Promise.allSettled(request.pending);
  const resumes = results.flatMap((result) =>
    result.status === "fulfilled" ? [result.value] : [],
  );
  const rejected = results.find((result) => result.status === "rejected");
  if (rejected?.status === "rejected") {
    await Promise.allSettled(resumes.map((resume) => Promise.resolve().then(resume)));
    throw rejected.reason;
  }
  return async () => {
    await Promise.allSettled(resumes.map((resume) => Promise.resolve().then(resume)));
  };
}
export function registerEditorSessionClose(
  scope: string,
  close: (discard?: boolean) => Promise<EditorSessionResume>,
) {
  let application: string | undefined;
  try {
    const identity: unknown = JSON.parse(scope);
    if (Array.isArray(identity) && typeof identity[0] === "string")
      application = identity[0];
  } catch { /* Existing consumers may use opaque scope strings. */ }
  const listener = (event: Event) => {
    const request = (event as CustomEvent<CloseRequest>).detail;
    // A native window owns its mounted account scope. Closing must not depend
    // on a second auth request while the backend is stopping/offline.
    const matches = request.scope !== undefined
      ? request.scope === scope
      : request.application !== undefined && request.application === application;
    if (matches) request.pending.push(close(request.discard === true));
  };
  window.addEventListener(eventName, listener);
  return () => window.removeEventListener(eventName, listener);
}

/** Revoking credentials is allowed only after save/close; a failed revocation re-registers first. */
export async function withClosedEditorSession<T>(
  scope: string,
  action: () => Promise<T>,
): Promise<T> {
  const resume = await closeEditorSession(scope);
  try {
    return await action();
  } catch (error) {
    await resume().catch(() => {});
    throw error;
  }
}
