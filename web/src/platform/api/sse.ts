import { createSseClient } from "@fpl/transfer/sse";
import { ApiError } from "@platform/api/client";
import { getCsrfToken, notifyAuthRequired } from "@platform/api/studioAuth";
import { coreRequest } from "@platform/embedded";

export const postSse = createSseClient({
  error: (message, problem, status) => new ApiError(message, problem, status),
  async send(path, body, signal) {
    const base = String(import.meta.env.VITE_API_BASE || "").replace(/\/$/, "");
    const csrf = getCsrfToken();
    const response = await fetch(
      await coreRequest(
        new Request(new URL(`${base}${path}`, window.location.origin), {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Accept: "text/event-stream",
            ...(csrf ? { "X-Core-CSRF": csrf } : {}),
          },
          credentials: "include",
          body: JSON.stringify(body),
          signal,
        }),
      ),
    );
    if (response.status === 401) notifyAuthRequired();
    return response;
  },
});
