export type EditorSessionResume = () => Promise<void>;
const eventName = "fpl:close-editor-session";
type CloseRequest = { scope: string; pending: Promise<EditorSessionResume>[] };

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
    for (const resume of resumes) await resume();
    throw rejected.reason;
  }
  return async () => {
    for (const resume of resumes) await resume();
  };
}
export function registerEditorSessionClose(
  scope: string,
  close: () => Promise<EditorSessionResume>,
) {
  const listener = (event: Event) => {
    const request = (event as CustomEvent<CloseRequest>).detail;
    if (request.scope === scope) request.pending.push(close());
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
    await resume();
    throw error;
  }
}
