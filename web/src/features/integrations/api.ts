import { createUploadTransfer } from "@platform/api/transfer";
import { type TransferOptions } from "@platform/api/transfer";
import type { components } from "@generated/api";
import { api, fetchApiBlob, fetchApiJson, unwrap } from "@platform/api/client";
import { coreProduct } from "@platform/embedded";
import {
  currentWorkshop,
  scopeSkillCatalog,
  withWorkshopTags,
  type SkillReceipt,
  type WorkshopId,
} from "./workshopScope";

export type ToolApi = components["schemas"]["ToolApiOut"];
export type ToolApiCatalog = components["schemas"]["ToolApiCatalogOut"];
export type ToolApiInput = components["schemas"]["ToolApiCreateIn"];
export type McpServer = components["schemas"]["McpOut"];
export type McpCatalog = components["schemas"]["McpCatalogOut"];
export type McpInput = components["schemas"]["McpCreateIn"];
export type McpTool = components["schemas"]["McpToolOut"];
export type Skill = components["schemas"]["SkillOut"] & {
  workshopIds?: WorkshopId[];
};
export type SkillCatalog = components["schemas"]["SkillCatalogOut"];
export type SkillVersion = components["schemas"]["SkillVersionOut"];
export type SkillMarkdown = components["schemas"]["SkillMarkdownOut"];
export type SkillFileList = components["schemas"]["SkillFileListOut"];
export type SkillFileEntry = components["schemas"]["SkillFileOut"];
export type SkillFileText = components["schemas"]["SkillFileTextOut"];

export const getToolApis = async () =>
  unwrap(await api.GET("/v1/integrations/tool-apis"));

export const createToolApi = async (body: ToolApiInput) =>
  unwrap(await api.POST("/v1/integrations/tool-apis", { body }));

export const updateToolApi = async (current: ToolApi, body: ToolApiInput) =>
  unwrap(
    await api.PATCH("/v1/integrations/tool-apis/{integration_id}", {
      params: { path: { integration_id: current.id } },
      body: { ...body, expected_revision: current.revision },
    }),
  );

export const deleteToolApi = async (current: ToolApi) =>
  unwrap(
    await api.DELETE("/v1/integrations/tool-apis/{integration_id}", {
      params: {
        path: { integration_id: current.id },
        query: { expected_revision: current.revision },
      },
    }),
  );

export const validateToolApi = async (current: ToolApi, input: unknown) =>
  unwrap(
    await api.POST("/v1/integrations/tool-apis/{integration_id}/validate", {
      params: { path: { integration_id: current.id } },
      body: { input: input as Record<string, never> },
    }),
  );

export const getMcpServers = async () =>
  unwrap(await api.GET("/v1/integrations/mcp"));

export const createMcpServer = async (body: McpInput) =>
  unwrap(await api.POST("/v1/integrations/mcp", { body }));

export const updateMcpServer = async (current: McpServer, body: McpInput) =>
  unwrap(
    await api.PATCH("/v1/integrations/mcp/{integration_id}", {
      params: { path: { integration_id: current.id } },
      body: { ...body, expected_revision: current.revision },
    }),
  );

export const deleteMcpServer = async (current: McpServer) =>
  unwrap(
    await api.DELETE("/v1/integrations/mcp/{integration_id}", {
      params: {
        path: { integration_id: current.id },
        query: { expected_revision: current.revision },
      },
    }),
  );

export const validateMcpServer = async (current: McpServer) =>
  unwrap(
    await api.POST("/v1/integrations/mcp/{integration_id}/validate", {
      params: { path: { integration_id: current.id } },
    }),
  );

export const getMcpTools = async (current: McpServer) =>
  unwrap(
    await api.GET("/v1/integrations/mcp/{integration_id}/tools", {
      params: { path: { integration_id: current.id } },
    }),
  );

export async function getSkills() {
  const workshop = currentWorkshop(coreProduct());
  const [catalog, imports] = await Promise.all([
    api.GET("/v1/integrations/skills").then(unwrap),
    fetchApiJson<{ items: SkillReceipt[] }>("/v1/resource-library/imports"),
  ]);
  return scopeSkillCatalog(catalog, imports.items, workshop);
}

export async function createSkill(
  file: File,
  enabled: boolean,
  tags: string[] = [],
  transfer: TransferOptions = {},
) {
  const uploadTransfer = createUploadTransfer(transfer.onProgress);
  const workshop = currentWorkshop(coreProduct());
  if (workshop && !tags.some((tag) => tag.startsWith("workshop:")))
    tags = withWorkshopTags(tags, [workshop]);

  return unwrap(
    await api.POST("/v1/integrations/skills", {
      fetch: uploadTransfer.fetch,
      body: { file: file as unknown as string, enabled, tags },
      bodySerializer() {
        const data = new FormData();
        data.set("file", file);
        data.set("enabled", String(enabled));
        tags.forEach((tag) => data.append("tags", tag));
        return uploadTransfer.capture(data);
      },
    }),
  );
}

export async function addSkillVersion(
  current: Skill,
  file: File,
  transfer: TransferOptions = {},
) {
  const uploadTransfer = createUploadTransfer(transfer.onProgress);

  return unwrap(
    await api.POST("/v1/integrations/skills/{skill_id}/versions", {
      fetch: uploadTransfer.fetch,
      params: { path: { skill_id: current.id } },
      body: {
        file: file as unknown as string,
        expected_revision: current.revision,
      },
      bodySerializer() {
        const data = new FormData();
        data.set("file", file);
        data.set("expected_revision", String(current.revision));
        return uploadTransfer.capture(data);
      },
    }),
  );
}

export const updateSkill = async (
  current: Skill,
  enabled: boolean,
  defaultVersion: string,
  tags?: string[],
) =>
  unwrap(
    await api.PATCH("/v1/integrations/skills/{skill_id}", {
      params: { path: { skill_id: current.id } },
      body: {
        expected_revision: current.revision,
        enabled,
        default_version: defaultVersion,
        ...(tags === undefined ? {} : { tags }),
      },
    }),
  );

export const deleteSkill = async (current: Skill) =>
  unwrap(
    await api.DELETE("/v1/integrations/skills/{skill_id}", {
      params: {
        path: { skill_id: current.id },
        query: { expected_revision: current.revision },
      },
    }),
  );

export const getSkillVersions = async (current: Skill) =>
  unwrap(
    await api.GET("/v1/integrations/skills/{skill_id}/versions", {
      params: { path: { skill_id: current.id } },
    }),
  );

export const getSkillMarkdown = async (current: Skill, version: string) =>
  unwrap(
    await api.GET(
      "/v1/integrations/skills/{skill_id}/versions/{version}/skill-md",
      {
        params: { path: { skill_id: current.id, version } },
      },
    ),
  );

export const getSkillFiles = async (current: Skill, version: string) =>
  unwrap(
    await api.GET(
      "/v1/integrations/skills/{skill_id}/versions/{version}/files",
      {
        params: { path: { skill_id: current.id, version } },
      },
    ),
  );

export const getSkillFileText = async (
  current: Skill,
  version: string,
  path: string,
) =>
  unwrap(
    await api.GET(
      "/v1/integrations/skills/{skill_id}/versions/{version}/files/content",
      {
        params: {
          path: { skill_id: current.id, version },
          query: { path },
        },
      },
    ),
  );

export const downloadSkillVersion = (current: Skill, version: string) =>
  fetchApiBlob(
    `/v1/integrations/skills/${encodeURIComponent(current.id)}/versions/${encodeURIComponent(version)}/content`,
  );

export const getValidationAttempts = async (offset = 0) =>
  unwrap(
    await api.GET("/v1/integrations/validation-attempts", {
      params: { query: { offset } },
    }),
  );

export const reconcileValidationAttempt = async (id: string) =>
  unwrap(
    await api.POST(
      "/v1/integrations/validation-attempts/{attempt_id}/reconcile",
      {
        params: { path: { attempt_id: id } },
      },
    ),
  );
