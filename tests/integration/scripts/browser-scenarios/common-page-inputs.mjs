import { coreRequire } from "../browser-dependencies.mjs";
import { fileInputs } from "../file-inputs.mjs";

// Only disabled integrations. These samples are never validated or executed.
export async function seedCommonPages(context, fixture, application) {
  const { post, resource, upload, createFolder, createProject } = fileInputs(context, fixture);
  await createProject(application, "公共文件项目验收");
  const publicFolderName = await createFolder();
  const publicFileName = "common-proof.txt";
  const data = Buffer.from("Native Go public file proof.");
  await resource(publicFileName, "text/plain", data);
  const native = await upload("native.txt", "text/plain", data);
  const disabled = {
    enabled: false,
    url: "http://127.0.0.1:1/not-contacted",
    tags: ["workshop:" + application],
  };
  await post("/v1/core/integrations/tool-apis", {
    ...disabled,
    name: "Synthetic tool",
    method: "GET",
    auth_kind: "none",
  });
  await post("/v1/core/integrations/mcp", {
    ...disabled,
    name: "Synthetic MCP",
    transport: "streamable_http",
  });
  const { zipSync } = coreRequire("fflate");
  await post(
    "/v1/core/integrations/skills",
    {
      file: {
        name: "sample.zip",
        mimeType: "application/zip",
        buffer: Buffer.from(
          zipSync({
            "SKILL.md": Buffer.from(
              "---\nname: Synthetic skill\ndescription: Synthetic file proof\n---\n# Native Skill file proof\n",
            ),
          }),
        ),
      },
      enabled: "false",
      tags: "workshop:" + application,
    },
    true,
  );
  return { publicFileName, publicFolderName, native };
}
