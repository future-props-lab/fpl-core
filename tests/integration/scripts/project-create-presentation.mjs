import { randomUUID } from "node:crypto";

const base = "/v1/presentation-workshop";
const library = "/apps/presentation-workshop";
const copySource = "列表重试验收";
const editorTitle = "冲突副本验收";

// Prepare a real source in the fixture account. Only the UI's creation
// request is faulted. Direct writes here simulate an independent editor.
export async function presentationEntry({
  page,
  origin,
  cookies,
  entry,
  rows,
  expect,
}) {
  const csrf = Object.entries(cookies).find(([name]) =>
    name.endsWith("_csrf"),
  )?.[1];
  if (!csrf) throw Error("Missing fixture CSRF cookie");
  const request = async (method, path, data) => {
    const response = await page.context().request.fetch(origin + base + path, {
      method,
      data,
      maxRedirects: 0,
      maxRetries: 0,
      headers: {
        Origin: origin,
        "X-CSRF-Token": csrf,
        "X-FPL-Operation-ID": randomUUID(),
      },
    });
    expect(response.status()).toBe(200);
    return response.json();
  };
  const button = (name) => page.getByRole("button", { name, exact: true });
  if (entry === "template" || entry === "example") {
    const template = entry === "template";
    const source = template
      ? { title: "模板验收", definition: { version: 2 } }
      : {
          title: "示例验收",
          document: {
            version: 3,
            width: 1280,
            height: 720,
            slides: [
              { id: "slide", background: "#FFFFFF", notes: "", elements: [] },
            ],
          },
        };
    const collection = template ? "/templates" : "/examples";
    const item = await request("POST", collection, source);
    expect(item.id).toMatch(/^[a-zA-Z0-9_-]+$/);
    const path = collection + "/" + item.id;
    return {
      start: library + "/templates",
      endpoint: base + path + "/documents",
      action: button(template ? "使用模板" : "基于示例新建").first(),
      dialogTitle: "新建演示文稿",
      name: source.title + "派生文稿",
      // Deleting a template or example cannot invalidate an independent copy.
      afterLoss: () =>
        request("DELETE", path + "?expected_revision=" + item.revision),
    };
  }

  const source = rows.find((row) => row.title === copySource);
  if (!source || !/^[a-zA-Z0-9_-]+$/.test(source.id))
    throw Error("Missing copy source");
  const path = "/projects/" + source.id;
  const original = await request("GET", path);
  const updateSource = () =>
    request("PUT", path, {
      title: "另一个窗口的修订",
      expected_revision: original.revision,
      document: original.document,
    });
  if (entry === "copy") {
    const action = button("文稿操作 " + source.title);
    return {
      start: library,
      action,
      submit: async () => {
        await action.click();
        await page
          .getByRole("menuitem", { name: "复制 " + source.title, exact: true })
          .click();
      },
      name: source.title + "（副本）",
    };
  }
  const action = button("另存为副本");
  return {
    start: library + path,
    action,
    submit: async () => {
      const title = page.locator(
        '.presentation-topbar input[aria-label="文稿名称"]',
      );
      await expect(title).toHaveValue(source.title);
      await updateSource();
      const conflict = page.waitForResponse(
        (res) =>
          res.request().method() === "PUT" &&
          new URL(res.url()).pathname === base + path,
      );
      await title.fill(editorTitle);
      await title.blur();
      expect((await conflict).status()).toBe(409);
      await action.click();
    },
    name: editorTitle + "（副本）",
    checkSource: async () => {
      const current = await request("GET", path);
      expect(current.title).toBe("另一个窗口的修订");
      expect(current.revision).toBe(original.revision + 1);
    },
  };
}
