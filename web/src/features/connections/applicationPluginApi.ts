import { fetchApiJson } from "@platform/api/client";

/** Credential material stays in the application's private data root. */
export type ApplicationPluginStatus = {
  connected: boolean;
  application?: string;
  account_id?: string;
  read_only?: boolean;
  expires?: string | number;
};
export const applicationPluginStatus = () =>
  fetchApiJson<ApplicationPluginStatus>("/v1/app/plugin");
export const pairApplicationPlugin = (readOnly: boolean) =>
  fetchApiJson<ApplicationPluginStatus>("/v1/app/plugin", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ read_only: readOnly }),
  });
export const revokeApplicationPlugin = () =>
  fetchApiJson<{ revoked: boolean }>("/v1/app/plugin", { method: "DELETE" });
