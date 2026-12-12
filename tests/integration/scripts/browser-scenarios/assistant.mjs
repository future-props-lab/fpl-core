import { resolve } from "node:path";
import { fileInputs } from "../file-inputs.mjs";

const resources = {
  "audio-annotation": "annotation",
  "galgame-workshop": "galgame",
  "visual-workshop": "visual",
  "video-editor": "video",
  "presentation-workshop": "presentation",
  "thought-workshop": "thought",
};

/** No model execution: verify that the shared assistant view can read its native state. */
export async function exerciseAssistant({
  application,
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const [response, catalog] = await Promise.all([
    page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/v1/amadeus/conversations",
    ),
    page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/v1/amadeus/operations",
    ),
    page.goto(fixture.origin + "/amadeus", { waitUntil: "domcontentloaded" }),
  ]);
  expect(response.status(), "Native assistant conversation API").toBe(200);
  expect(catalog.status(), "Native assistant operation catalog").toBe(200);
  const resource = resources[application];
  const knowledge = resource === "thought";
  const list = resource + (knowledge ? ".knowledge_bases" : ".list_projects");
  const detail = resource + (knowledge ? ".knowledge_base" : ".get_project");
  const path = `/v1/${application}/${knowledge ? "knowledge-bases" : "projects"}`;
  const { items } = await catalog.json();
  for (const [id, endpoint] of [[list, path], [detail, path + "/{project_id}"]]) {
    expect(items).toContainEqual(
      expect.objectContaining({ id, resource, method: "GET", path: endpoint }),
    );
  }
  const { get, post } = fileInputs(page.context(), fixture);
  const result = await post("/v1/amadeus/operations/read", { operation: list });
  expect(result.status_code).toBe(200);
  expect(result.result).toEqual(await get(path));
  await expect(page.locator(".amadeus-window")).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "向 Amadeus 提问", exact: true }),
  ).toBeVisible();
  await expect
    .poll(() =>
      page
        .locator("img")
        .evaluateAll(
          (images) =>
            images.filter(
              (i) => i.getClientRects().length && i.naturalWidth === 0,
            ).length,
        ),
    )
    .toBe(0);
  await page.screenshot({
    path: resolve(output, "assistant.png"),
    fullPage: true,
  });
  steps.push({
    path: "/amadeus",
    body: (await page.locator("body").innerText()).slice(0, 2000),
    modelCalls: 0,
    projectRead: { list, detail, status: result.status_code },
    avatarRenderers: await page
      .locator("[data-avatar-renderer]")
      .evaluateAll((nodes) =>
        nodes.map((n) => n.getAttribute("data-avatar-renderer")),
      ),
  });
  await page.getByRole("button", { name: "展开数字人", exact: true }).click();
  await expect(page.locator(".amadeus-stage")).toBeVisible();
  await page.getByRole("button", { name: "折叠数字人", exact: true }).click();
  await expect(page.locator(".amadeus-stage")).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: resolve(output, "assistant-narrow.png"),
    fullPage: true,
  });
}
