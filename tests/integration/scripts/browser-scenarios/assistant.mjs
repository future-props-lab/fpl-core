import { resolve } from "node:path";
/** No model execution: verify that the shared assistant view can read its native state. */
export async function exerciseAssistant({
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const loaded = page.waitForResponse(
    (r) => new URL(r.url()).pathname === "/v1/amadeus/conversations",
  );
  await page.goto(fixture.origin + "/amadeus", {
    waitUntil: "domcontentloaded",
  });
  await expect(page.locator(".amadeus-window")).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "向 Amadeus 提问", exact: true }),
  ).toBeVisible();
  const response = await loaded;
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
    avatarRenderers: await page
      .locator("[data-avatar-renderer]")
      .evaluateAll((nodes) =>
        nodes.map((n) => n.getAttribute("data-avatar-renderer")),
      ),
  });
  expect(response.status(), "Native assistant conversation API").toBe(200);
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
