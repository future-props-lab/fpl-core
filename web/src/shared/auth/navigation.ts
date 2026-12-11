const key = (application: string) => "fpl-auth-return:" + application;
/** Accept only the application's declared entry or public shell routes on this origin. */
export function applicationReturnPath(value: string | null, entryPath: string) {
  if (!value || !value.startsWith("/") || value.startsWith("//"))
    return entryPath;
  const url = new URL(value, location.origin);
  if (url.origin !== location.origin) return entryPath;
  const path = url.pathname;
  return path === entryPath ||
    path.startsWith(entryPath + "/") ||
    path === "/core" ||
    path.startsWith("/core/") ||
    path === "/amadeus" ||
    path.startsWith("/amadeus/")
    ? url.pathname + url.search
    : entryPath;
}
export function rememberApplicationReturn(
  application: string,
  entryPath: string,
) {
  const value = applicationReturnPath(
    location.pathname + location.search,
    entryPath,
  );
  try {
    sessionStorage.setItem(key(application), value);
  } catch {
    /* A restricted tab returns to the declared application entry. */
  }
}
export function consumeApplicationReturn(
  application: string,
  entryPath: string,
) {
  let value: string | null = null;
  try {
    value = sessionStorage.getItem(key(application));
    sessionStorage.removeItem(key(application));
  } catch {
    /* No persisted return location is required for authentication. */
  }
  return applicationReturnPath(value, entryPath);
}
export function applicationLoginURL(value: unknown) {
  if (typeof value !== "string") throw new Error("Core 返回的登录地址无效。");
  const url = value.startsWith("/") && !value.startsWith("//")
    ? new URL(value, location.origin)
    : new URL(value);
  if (
    !["http:", "https:"].includes(url.protocol) ||
    !["127.0.0.1", "localhost", "[::1]"].includes(url.hostname) ||
    url.username ||
    url.password
  )
    throw new Error("Core 登录必须使用本机服务地址。");
  return url.href;
}

export type ApplicationNavigationPort = {
  returnTo(path: string): "reload" | "same-document";
  signIn(url: string): void;
};
/** Callback and shell pages may use different HTML entries, so browsers reload the target. */
export const browserApplicationNavigation: ApplicationNavigationPort = {
  returnTo(path) {
    location.replace(path);
    return "reload";
  },
  signIn(url) {
    location.assign(url);
  },
};
