import { announceApplicationDataChange } from "./applicationUpdates.ts";
import { getEditorSessionId } from "./sessionIdentity.ts";
const eventName = "fpl:editor-request";
type RequestLease = { application: string; pending: Promise<() => void>[] };
const noop = () => {};
export function registerEditorRequests(
  application: string,
  begin: () => Promise<() => void>,
) {
  const listener = (event: Event) => {
    const detail = (event as CustomEvent<RequestLease>).detail;
    if (detail.application === application) detail.pending.push(begin());
  };
  window.addEventListener(eventName, listener);
  return () => window.removeEventListener(eventName, listener);
}
export async function beginEditorRequest(
  application: string | undefined,
  request: Request,
): Promise<() => void> {
  if (
    !application ||
    typeof window === "undefined" ||
    ["GET", "HEAD", "OPTIONS"].includes(request.method)
  )
    return noop;
  const path = new URL(request.url).pathname;
  // Registration and authentication must never recursively activate a lease.
  if (
    path === "/v1/app/editor-session" ||
    path === "/__hub/lifecycle" ||
    /^\/v1\/(?:core\/)?(?:auth|identity|session)(?:\/|$)/.test(path) ||
    /^\/v1\/app\/(?:local-session|login)(?:\/|$)/.test(path)
  )
    return noop;
  const detail: RequestLease = { application, pending: [] };
  window.dispatchEvent(new CustomEvent(eventName, { detail }));
  const results = await Promise.allSettled(detail.pending);
  const releases = results.flatMap((result) =>
    result.status === "fulfilled" ? [result.value] : [],
  );
  let done = false;
  const release = () => {
    if (!done) {
      done = true;
      for (const end of releases) end();
    }
  };
  const failed = results.find((result) => result.status === "rejected");
  if (failed?.status === "rejected") {
    release();
    throw failed.reason;
  }
  return release;
}
/** Activate before binding headers; both raw fetch and generated SDK clients use this adapter. */
export async function withEditorRequest(
  application: string | undefined,
  request: Request,
  send: (request: Request) => Promise<Response>,
): Promise<Response> {
  const release = await beginEditorRequest(application, request);
  try {
    if (application && !["GET", "HEAD", "OPTIONS"].includes(request.method)) {
      const id = getEditorSessionId(application);
      if (id) request.headers.set("X-FPL-Editor-Session", id);
      else request.headers.delete("X-FPL-Editor-Session");
    }
    const response = await send(request);
    if (
      response.ok &&
      !["GET", "HEAD", "OPTIONS"].includes(request.method) &&
      new URL(request.url).pathname.startsWith("/v1/") &&
      !/\/(?:editor-session|auth|identity|session|local-session|login)(?:\/|$)/.test(
        new URL(request.url).pathname,
      )
    )
      announceApplicationDataChange(application);
    return response;
  } finally {
    release();
  }
}
