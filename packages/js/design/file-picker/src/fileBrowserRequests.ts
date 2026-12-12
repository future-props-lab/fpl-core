import type { FileRequest, ProjectFileRequests } from "./fileBrowserTypes";

export async function browserJson<T>(
  request: FileRequest,
  path: string,
  init?: RequestInit,
): Promise<T> {
  const response = await request(path, init);
  if (!response.ok) {
    let detail = "";
    try {
      const data = await response.json();
      detail =
        typeof data.detail === "string" ? data.detail : data.message || "";
    } catch {
      /* The status remains useful for non-JSON errors. */
    }
    throw new Error(
      response.status === 409
        ? "文件已被修改，请刷新后重试。"
        : `文件操作失败（${response.status}）${detail ? `：${detail}` : ""}`,
    );
  }
  if (response.status === 204) return undefined as T;
  return response.json();
}

/** All operations go through the same host session, build and request lifecycle. */
export function browserRequests(request: FileRequest) {
  const json = <T>(path: string, init?: RequestInit) =>
    browserJson<T>(request, path, init);
  const project: ProjectFileRequests = {
    async read<T>(path: string, signal?: AbortSignal) {
      signal?.throwIfAborted();
      const result = await json<T>(path, { signal });
      signal?.throwIfAborted();
      return result;
    },
    write(path, method, body, signal) {
      if (body === undefined) return json(path, { method, signal });
      return json(path, {
        method,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal,
      });
    },
    upload(path, file, signal, fields) {
      const body = new FormData();
      body.set("upload", file);
      for (const [key, value] of Object.entries(fields ?? {})) {
        if (key !== "upload") body.set(key, value);
      }
      return json(path, { method: "POST", body, signal });
    },
  };
  return { json, project };
}
