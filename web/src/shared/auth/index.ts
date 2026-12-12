export { useApplicationSession } from "./useApplicationSession";
export type {
  ApplicationIdentity,
  ApplicationAuthRequest,
  ApplicationSessionOptions,
} from "./useApplicationSession";
export { applicationReturnPath } from "./navigation";

export type { ApplicationNavigationPort } from "./navigation";
export { createWorkshopAuthGate, type WorkshopSession } from "./WorkshopSession";
export {
  AccountAccessProvider,
  useAccountId,
  useAccountPermission,
} from "./AccountAccess";
export {
  AUTH_REQUIRED_EVENT,
  PERMISSIONS_CHANGED_EVENT,
  createWorkshopSessionHeaders,
  notifyAuthRequired,
  notifyPermissionsChanged,
} from "./sessionHeaders";
