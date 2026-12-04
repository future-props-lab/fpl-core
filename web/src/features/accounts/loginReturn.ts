/** Only the provider's canonical SSO request may resume after password sign-in. */
export function authorizationReturn(value: string | null): string | null {
  if (!value?.startsWith("/v1/identity/authorize?")) return null;
  try {
    const url = new URL(value, "http://localhost");
    if (
      url.origin !== "http://localhost" ||
      url.pathname !== "/v1/identity/authorize" ||
      url.hash
    )
      return null;
    const keys = [...url.searchParams.keys()];
    if (
      keys.length !== 2 ||
      new Set(keys).size !== 2 ||
      !keys.includes("application_id") ||
      !keys.includes("state")
    )
      return null;
    const application = url.searchParams.get("application_id"),
      state = url.searchParams.get("state");
    const bytes = new TextEncoder().encode(state || "").length;
    if (!application || !state || bytes < 16 || bytes > 128) return null;
    return url.pathname + url.search;
  } catch {
    return null;
  }
}
