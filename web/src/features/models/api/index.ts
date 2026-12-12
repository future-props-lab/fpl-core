import type { components } from "@generated/api";
import { api, fetchApiBlob, unwrap } from "@platform/api/client";
import { historyJson, historyBundle } from "./history";

export type Catalog = Omit<
  components["schemas"]["ModelCatalogOut"],
  "providers"
> & {
  providers: (components["schemas"]["ProviderOut"] & {
    icon?: string;
    models: (components["schemas"]["ModelEntryOut"] & { icon?: string })[];
  })[];
};
export type Provider = components["schemas"]["ProviderOut"] & {
  icon?: string;
};
export type ProviderInput = Omit<
  components["schemas"]["ProviderIn"],
  "expected_catalog_revision"
> & { icon?: string };
export type ModelEntry = components["schemas"]["ModelEntryOut"] & {
  icon?: string;
};
export type ModelCategory = components["schemas"]["ModelCategoryOut"];
export type ModelInput = Omit<
  components["schemas"]["ModelEntryIn"],
  "expected_catalog_revision"
> & { icon?: string };
export type CallLog = components["schemas"]["CallLogOut"];
export type CallLogItem = components["schemas"]["CallLogListItem"];
type CallLogList = components["schemas"]["CallLogListOut"];
type CallLogStats = components["schemas"]["CallLogStatsOut"];
export async function getCatalog(): Promise<Catalog> {
  return unwrap(await api.GET("/v1/model-providers"));
}

export async function getModelCategories() {
  return unwrap(await api.GET("/v1/model-categories"));
}

export async function createProvider(body: ProviderInput, revision: number) {
  return unwrap(
    await api.POST("/v1/model-providers", {
      body: { ...body, expected_catalog_revision: revision },
    }),
  );
}

export async function updateProvider(
  id: string,
  body: ProviderInput,
  revision: number,
) {
  return unwrap(
    await api.PATCH("/v1/model-providers/{provider_id}", {
      params: { path: { provider_id: id } },
      body: { ...body, expected_catalog_revision: revision },
    }),
  );
}

export async function setProviderEnabled(
  id: string,
  enabled: boolean,
  revision: number,
) {
  return unwrap(
    await api.POST("/v1/model-providers/{provider_id}/enabled", {
      params: { path: { provider_id: id } },
      body: { enabled, expected_catalog_revision: revision },
    }),
  );
}

export async function deleteProvider(id: string, revision: number) {
  return unwrap(
    await api.DELETE("/v1/model-providers/{provider_id}", {
      params: {
        path: { provider_id: id },
        query: { expected_catalog_revision: revision },
      },
    }),
  );
}

export async function addModel(
  providerId: string,
  body: ModelInput,
  revision: number,
) {
  return unwrap(
    await api.POST("/v1/model-providers/{provider_id}/models", {
      params: { path: { provider_id: providerId } },
      body: { ...body, expected_catalog_revision: revision },
    }),
  );
}

export async function updateModel(
  id: string,
  body: ModelInput,
  revision: number,
) {
  return unwrap(
    await api.PATCH("/v1/model-entries/{model_id}", {
      params: { path: { model_id: id } },
      body: { ...body, expected_catalog_revision: revision },
    }),
  );
}

export async function deleteModel(id: string, revision: number) {
  return unwrap(
    await api.DELETE("/v1/model-entries/{model_id}", {
      params: {
        path: { model_id: id },
        query: { expected_catalog_revision: revision },
      },
    }),
  );
}

export type LogFilters = {
  q: string;
  callSource: string;
  providerKind: string;
  model: string;
  apiKeyId: string;
  status: string;
  from: string;
  to: string;
  page: number;
  pageSize: number;
};

export async function getLogs(filters: LogFilters): Promise<CallLogList> {
  return historyJson(
    "调用日志",
    await api.GET("/v1/llm-call-logs", {
      parseAs: "text",
      params: {
        query: {
          q: filters.q || undefined,
          call_source: filters.callSource || undefined,
          provider_kind: filters.providerKind || undefined,
          model: filters.model || undefined,
          api_key_id: filters.apiKeyId || undefined,
          status: filters.status || undefined,
          from: filters.from || undefined,
          to: filters.to || undefined,
          page: filters.page,
          page_size: filters.pageSize,
        },
      },
    }),
  );
}

export async function getLogStats(): Promise<CallLogStats> {
  return historyJson(
    "调用日志",
    await api.GET("/v1/llm-call-logs/stats", { parseAs: "text" }),
  );
}

export async function getLog(id: string): Promise<CallLog> {
  return historyJson(
    "调用日志",
    await api.GET("/v1/llm-call-logs/{log_id}", {
      parseAs: "text",
      params: { path: { log_id: id } },
    }),
  );
}

export async function downloadLogReproduction(id: string) {
  return historyBundle(
    fetchApiBlob(
      `/v1/llm-call-logs/${encodeURIComponent(id)}/reproduction-bundle`,
    ),
  );
}

export async function deleteLog(id: string): Promise<Record<string, boolean>> {
  return historyJson(
    "删除调用日志",
    await api.DELETE("/v1/llm-call-logs/{log_id}", {
      parseAs: "text",
      params: { path: { log_id: id } },
    }),
  );
}

export async function batchDeleteLogs(
  ids: string[],
): Promise<Record<string, number>> {
  return historyJson(
    "删除调用日志",
    await api.POST("/v1/llm-call-logs/batch-delete", {
      parseAs: "text",
      body: { ids },
    }),
  );
}

export async function getModelTestConversation(
  id: string,
): Promise<components["schemas"]["ModelTestConversationOut"]> {
  return historyJson(
    "旧测试记录",
    await api.GET("/v1/model-test/conversations/{conversation_id}", {
      parseAs: "text",
      params: { path: { conversation_id: id } },
    }),
  );
}
