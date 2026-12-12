import { getEditorSessionId } from "../lifecycle";

export const AUTH_REQUIRED_EVENT = "future-props:auth-required";
export const PERMISSIONS_CHANGED_EVENT = "future-props:permissions-changed";

export function notifyAuthRequired() {
  window.dispatchEvent(new Event(AUTH_REQUIRED_EVENT));
}

export function notifyPermissionsChanged() {
  window.dispatchEvent(new Event(PERMISSIONS_CHANGED_EVENT));
}

/** The host selects its cookie. Always read after the previous request may have rotated it. */
export function createWorkshopSessionHeaders({
  csrfCookie,
  application,
}: {
  csrfCookie: string;
  application?: string;
}) {
  const prefix = csrfCookie + "=";
  function getCsrfToken() {
    const item = document.cookie
      .split(";")
      .map((value) => value.trim())
      .find((value) => value.startsWith(prefix));
    return item ? decodeURIComponent(item.slice(prefix.length)) : "";
  }

  function applySessionHeaders(request: Request): Request {
    if (["GET", "HEAD", "OPTIONS"].includes(request.method.toUpperCase()))
      return request;
    const editor = application && getEditorSessionId(application);
    if (editor) request.headers.set("X-FPL-Editor-Session", editor);
    const csrf = getCsrfToken();
    if (csrf) request.headers.set("X-CSRF-Token", csrf);
    return request;
  }
  return { getCsrfToken, applySessionHeaders };
}
