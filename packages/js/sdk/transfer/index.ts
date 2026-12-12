/** Per-request transfer measurements. No process-wide request or credential state. */
export type TransferProgress = {
  direction: "upload" | "download";
  phase: "transferring" | "processing" | "completed";
  loaded: number;
  total?: number;
  bytesPerSecond: number;
};
export type TransferOptions = {
  onProgress?: (progress: TransferProgress) => void;
};
export type TransferRequestInit = RequestInit & TransferOptions;

type Dispatch = (request: Request) => Promise<Response>;
export type TransferSender = (
  request: Request,
  dispatch: Dispatch,
) => Promise<Response>;

/** Both the default fetch and per-call overrides enter the host lifecycle once. */
export function createTransferClient(send: TransferSender) {
  function transferFetch(onProgress?: TransferOptions["onProgress"]): Dispatch {
    return (request) =>
      send(request, async (active) => {
        if (!onProgress) return fetch(active);
        if (
          active.headers.get("content-type")?.startsWith("multipart/form-data")
        ) {
          return uploadRequest(active, await active.formData(), onProgress);
        }
        return measureResponse(await fetch(active), onProgress);
      });
  }

  // Capture each serializer's FormData separately to avoid reparsing large files.
  function createUploadTransfer(onProgress?: TransferOptions["onProgress"]) {
    let body: FormData | undefined;
    return {
      capture(value: FormData) {
        body = value;
        return value;
      },
      fetch(request: Request) {
        return send(request, async (active) => {
          if (!onProgress) return fetch(active);
          if (!body) throw new Error("上传内容尚未准备好");
          return uploadRequest(active, body, onProgress);
        });
      },
    };
  }

  // The host already serialized and authenticated the request. Preserve its
  // headers and forward the caller's cancellation signal to either transport.
  async function request(
    request: Request,
    {
      body,
      signal,
      onProgress,
    }: Pick<TransferRequestInit, "body" | "signal" | "onProgress">,
  ) {
    const multipart = body instanceof FormData;
    const response = await send(request, (active) => {
      if (multipart && onProgress) {
        return uploadRequest(new Request(active, { signal }), body, onProgress);
      }
      return signal ? fetch(active, { signal }) : fetch(active);
    });
    return measureResponse(response, multipart ? undefined : onProgress);
  }

  return {
    fetch: transferFetch(),
    createUploadTransfer,
    transferFetch,
    request,
  };
}

function meter(
  direction: TransferProgress["direction"],
  onProgress: TransferOptions["onProgress"],
) {
  let lastTime = performance.now();
  let lastLoaded = 0;
  let speed = 0;
  return (
    loaded: number,
    total?: number,
    phase: TransferProgress["phase"] = "transferring",
  ) => {
    const now = performance.now();
    const elapsed = now - lastTime;
    if (elapsed >= 200 || phase !== "transferring") {
      speed =
        elapsed > 0 ? Math.max(0, ((loaded - lastLoaded) * 1000) / elapsed) : 0;
      lastTime = now;
      lastLoaded = loaded;
    }
    onProgress?.({ direction, phase, loaded, total, bytesPerSecond: speed });
  };
}

/** Count decoded response bytes only against a comparable (uncompressed) length. */
export function measureResponse(
  response: Response,
  onProgress?: TransferOptions["onProgress"],
): Response {
  if (
    !onProgress ||
    !response.body ||
    !response.ok ||
    response.headers.get("content-type")?.includes("text/event-stream")
  )
    return response;
  const length = Number(response.headers.get("content-length"));
  const encoding = response.headers.get("content-encoding");
  let total =
    (!encoding || encoding === "identity") && length > 0 ? length : undefined;
  const report = meter("download", onProgress);
  report(0, total);
  const reader = response.body.getReader();
  let loaded = 0;
  let cancelled = false;
  const body = new ReadableStream<Uint8Array>({
    async pull(controller) {
      try {
        const next = await reader.read();
        if (cancelled) return;
        if (next.done) {
          report(loaded, total, "completed");
          controller.close();
          reader.releaseLock();
        } else {
          loaded += next.value.byteLength;
          if (total != null && loaded > total) total = undefined;
          report(loaded, total);
          controller.enqueue(next.value);
        }
      } catch (error) {
        controller.error(error);
        reader.releaseLock();
      }
    },
    async cancel(reason) {
      cancelled = true;
      try {
        await reader.cancel(reason);
      } finally {
        reader.releaseLock();
      }
    },
  });
  return new Response(body, {
    status: response.status,
    statusText: response.statusText,
    headers: response.headers,
  });
}

function uploadRequest(
  request: Request,
  body: FormData,
  onProgress?: TransferOptions["onProgress"],
): Promise<Response> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const report = meter("upload", onProgress);
    let loaded = 0;
    let total: number | undefined;
    const abort = () => {
      cleanup();
      xhr.abort();
      reject(new DOMException("请求已取消", "AbortError"));
    };
    const cleanup = () => {
      request.signal.removeEventListener("abort", abort);
      xhr.upload.onprogress = xhr.upload.onload = null;
      xhr.onload = xhr.onerror = xhr.onabort = xhr.ontimeout = null;
    };
    if (request.signal.aborted) {
      abort();
      return;
    }
    xhr.open(request.method, request.url);
    xhr.withCredentials = request.credentials === "include";
    xhr.responseType = "blob";
    request.headers.forEach((value, key) => {
      if (key.toLowerCase() !== "content-type")
        xhr.setRequestHeader(key, value);
    });
    request.signal.addEventListener("abort", abort, { once: true });
    xhr.upload.onprogress = (event) => {
      loaded = event.loaded;
      total = event.lengthComputable ? event.total : undefined;
      report(loaded, total);
    };
    xhr.upload.onload = () => report(loaded, total, "processing");
    xhr.onload = () => {
      cleanup();
      try {
        const headers = new Headers();
        xhr
          .getAllResponseHeaders()
          .trim()
          .split(/[\r\n]+/)
          .filter(Boolean)
          .forEach((line) => {
            const colon = line.indexOf(":");
            if (colon > 0)
              headers.append(
                line.slice(0, colon),
                line.slice(colon + 1).trim(),
              );
          });
        const response = new Response(
          [204, 205, 304].includes(xhr.status) ? null : xhr.response,
          { status: xhr.status, statusText: xhr.statusText, headers },
        );
        if (response.ok) report(loaded, total, "completed");
        resolve(response);
      } catch (error) {
        reject(error);
      }
    };
    xhr.onerror = () => {
      cleanup();
      reject(new TypeError("网络连接失败，请检查网络后重试"));
    };
    xhr.onabort = () => {
      cleanup();
      reject(new DOMException("请求已取消", "AbortError"));
    };
    xhr.ontimeout = () => {
      cleanup();
      reject(new TypeError("上传超时，请重试"));
    };
    try {
      report(0);
      if (!request.signal.aborted) xhr.send(body);
    } catch (error) {
      cleanup();
      reject(error);
    }
  });
}
