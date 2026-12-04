import type { FileBrowserScope } from "./fileBrowserTypes";

/** Recovery IDs belong to the account and provider that submitted the import. */
export function importRecovery(
  scope: FileBrowserScope | undefined,
  namespace: string,
  parent: string | null | undefined,
  signature: string,
) {
  if (!scope?.accountId || !scope.serviceOrigin)
    throw Error("导入需要明确当前账号与服务范围，请重新打开文件页。");
  const key = JSON.stringify([
    "file-import",
    namespace,
    scope.serviceOrigin,
    scope.accountId,
    parent || "root",
    signature,
  ]);
  let requestId: string = crypto.randomUUID();
  try {
    requestId = sessionStorage.getItem(key) || requestId;
    sessionStorage.setItem(key, requestId);
  } catch {
    /* Server receipts remain authoritative when storage is unavailable. */
  }
  return {
    requestId,
    complete() {
      try {
        if (sessionStorage.getItem(key) === requestId)
          sessionStorage.removeItem(key);
      } catch {
        /* Storage may be unavailable. */
      }
    },
  };
}
