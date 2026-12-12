import {
  createTransferClient,
  type TransferRequestInit,
  type TransferSender,
} from "./index.ts";

type Problem = { code?: string; [key: string]: unknown };
type WorkshopPorts = {
  baseUrl?: string;
  send: TransferSender;
  applySessionHeaders: (request: Request) => Request;
  addApplicationBuild: (request: Request) => Request;
  observeApplicationBuild: (response: Response) => void;
  notifyAuthRequired: () => void;
  notifyPermissionsChanged: () => void;
  errors: {
    ApiError: new (message: string, problem: Problem, status: number) => Error;
    parseProblemDetail: (value: unknown) => Problem;
    problemDetailMessage: (problem: Problem) => string;
  };
};

export type ApiDownload = {
  blob: Blob;
  filename: string | null;
};

export function filenameFromContentDisposition(
  value: string | null,
): string | null {
  if (!value) return null;
  const encoded = value.match(/filename\*\s*=\s*UTF-8''([^;]+)/i)?.[1];
  if (encoded) {
    try {
      return decodeURIComponent(encoded.trim()).replace(/[\\/]/g, "_");
    } catch {
      // Fall through to the quoted/plain filename form.
    }
  }
  const plain = value.match(/filename\s*=\s*(?:"((?:\\.|[^"])*)"|([^;]+))/i);
  const filename = (plain?.[1] ?? plain?.[2])?.trim().replace(/\\"/g, '"');
  return filename ? filename.replace(/[\\/]/g, "_") : null;
}

/** Bind once per application. The host owns credentials, editor registration and error identity. */
export function createWorkshopClient({
  baseUrl = "",
  send,
  applySessionHeaders,
  addApplicationBuild,
  observeApplicationBuild,
  notifyAuthRequired,
  notifyPermissionsChanged,
  errors: { ApiError, parseProblemDetail, problemDetailMessage },
}: WorkshopPorts) {
  const transfers = createTransferClient(send);
  const prepare = (request: Request) =>
    addApplicationBuild(applySessionHeaders(request));

  function apiUrl(path: string) {
    const base = baseUrl.replace(/\/$/, "");
    const normalized = path.startsWith("/") ? path : `/${path}`;
    return base
      ? base + normalized
      : new URL(normalized, window.location.origin).toString();
  }

  function checkPermissions(status: number, problem: Problem) {
    if (
      status === 403 &&
      ["insufficient_permission", "insufficient_scope"].includes(
        String(problem.code),
      )
    )
      notifyPermissionsChanged();
  }

  const middleware = {
    async onRequest({ request }: { request: Request }) {
      return prepare(request);
    },
    async onResponse({
      response,
      schemaPath,
    }: {
      response: Response;
      schemaPath: string;
    }) {
      observeApplicationBuild(response);
      if (response.status === 401 || response.status === 403) {
        const problem = parseProblemDetail(
          await response
            .clone()
            .json()
            .catch(() => ({})),
        );
        if (
          response.status === 401 &&
          (schemaPath !== "/v1/auth/reauth" ||
            problem.code !== "invalid_credentials")
        )
          notifyAuthRequired();
        checkPermissions(response.status, problem);
      }
      return response;
    },
  };

  async function requestApi(
    path: string,
    init: TransferRequestInit = {},
  ): Promise<Response> {
    const { signal, onProgress, ...requestInit } = init;
    const request = prepare(
      new Request(apiUrl(path), { ...requestInit, credentials: "include" }),
    );
    const response = await transfers.request(request, {
      body: requestInit.body,
      signal,
      onProgress,
    });
    observeApplicationBuild(response);
    // Raw HTTP requests have no OpenAPI operation to identify a reauthentication challenge.
    if (response.status === 401) notifyAuthRequired();
    if (!response.ok) {
      const problem = parseProblemDetail(
        await response.json().catch(() => ({})),
      );
      checkPermissions(response.status, problem);
      throw new ApiError(
        problemDetailMessage(problem),
        problem,
        response.status,
      );
    }
    return response;
  }

  async function fetchApiJson<T>(
    path: string,
    init: TransferRequestInit = {},
  ): Promise<T> {
    const response = await requestApi(path, init);
    return (await response.json()) as T;
  }

  async function fetchApiBlob(
    path: string,
    init: TransferRequestInit = {},
  ): Promise<Blob> {
    const response = await requestApi(path, init);
    return response.blob();
  }

  async function fetchApiDownload(
    path: string,
    init: TransferRequestInit = {},
  ): Promise<ApiDownload> {
    const response = await requestApi(path, init);
    return {
      blob: await response.blob(),
      filename: filenameFromContentDisposition(
        response.headers.get("Content-Disposition"),
      ),
    };
  }
  async function unwrap<T>(result: {
    data?: T;
    error?: unknown;
    response: Response;
  }): Promise<T> {
    if (result.data !== undefined) return result.data;
    if (result.response.status === 204 && result.response.ok)
      return undefined as T;
    const problem = parseProblemDetail(result.error);
    throw new ApiError(
      problemDetailMessage(problem),
      problem,
      result.response.status,
    );
  }

  return {
    options: {
      baseUrl,
      credentials: "include" as const,
      fetch: transfers.fetch,
    },
    middleware,
    createUploadTransfer: transfers.createUploadTransfer,
    transferFetch: transfers.transferFetch,
    requestApi,
    fetchApiJson,
    fetchApiBlob,
    fetchApiDownload,
    unwrap,
  };
}
