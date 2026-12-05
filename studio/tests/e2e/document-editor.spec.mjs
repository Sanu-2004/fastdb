import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

const collection = "/api/v1/databases/showcase/collections/orders";
const path = collection + "/documents/YQ";
const original = '{"_id":"a","details":{"lots":[{"quantity":2}],"amount":9007199254740993001,"a/b~c":true}}';

async function send(server, method, route, source, match) {
  const headers = new Headers({ Authorization: "Bearer " + server.admin });
  if (source !== undefined) headers.set("Content-Type", "application/json");
  if (match) headers.set("If-Match", match);
  const response = await fetch(server.origin + route, { method, headers, body: source });
  expect(response.ok).toBe(true);
  return response;
}

async function browse(page, server, bearer) {
  await page.goto(server.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(bearer);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByRole("button", { name: "showcase", exact: true }).click();
  const explorer = page.getByRole("region", { name: "Collection explorer" });
  await explorer.getByRole("button", { name: "Browse collections" }).click();
  await explorer.getByRole("button", { name: "orders", exact: true }).click();
  return explorer;
}

test("inspects exact JSON and edits nested values through Patch and operators", async ({ page }) => {
  const server = await launchStudio();
  try {
    await server.request("POST", "/api/v1/databases/showcase/collections", { name: "orders" });
    await send(server, "POST", collection + "/documents", original);
    await page.setViewportSize({ width: 360, height: 800 });
    let explorer = await browse(page, server, server.reader);
    await explorer.getByRole("button", { name: "Inspect document" }).click();
    const editor = page.getByRole("dialog", { name: "Document a" });
    await editor.getByText("JSON source", { exact: true }).click();
    await expect(editor.locator("pre")).toContainText("9007199254740993001");
    await expect(editor.getByLabel("Edit method")).toHaveCount(0);
    await editor.getByRole("button", { name: "Close", exact: true }).click();

    explorer = await browse(page, server, server.admin);
    await explorer.getByRole("button", { name: "Inspect document" }).click();
    for (const name of ["details", "lots", "0"]) await editor.getByText(name, { exact: true }).click();
    await editor.getByRole("button", { name: "Edit /details/lots/0/quantity" }).click();
    await editor.getByLabel("Field JSON value").fill("7");
    await editor.getByRole("button", { name: "Stage replacement" }).click();
    const input = editor.getByLabel("Edit JSON");
    await expect(input).toHaveValue(/\/details\/lots\/0\/quantity/);
    await editor.getByRole("button", { name: "Apply edit" }).click();
    await expect(editor.getByText("Document saved.")).toBeVisible();

    await editor.getByLabel("Edit method").selectOption("patch");
    await input.fill('[{"op":"add","path":"/details/lots/-","value":{"quantity":3}},{"op":"replace","path":"/details/a~1b~0c","value":false}]');
    await editor.getByRole("button", { name: "Apply edit" }).click();
    await expect(editor.getByText("Document saved.")).toBeVisible();
    await editor.getByLabel("Edit method").selectOption("operators");
    await input.fill('{"update":{"$inc":{"/details/lots/0/quantity":1}}}');
    await editor.getByRole("button", { name: "Apply edit" }).click();
    await expect(editor.getByText("Document saved.")).toBeVisible();
    const saved = await (await send(server, "GET", path)).text();
    expect(saved).toContain("9007199254740993001");
    expect(JSON.parse(saved).document.details.lots).toEqual([{ quantity: 8 }, { quantity: 3 }]);
    expect(JSON.parse(saved).document.details["a/b~c"]).toBe(false);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  } finally {
    await server.stop();
  }
});

test("creates documents, reports schema and stale revisions, reloads and confirms deletion", async ({ page }) => {
  const server = await launchStudio();
  try {
    await server.request("POST", "/api/v1/databases/showcase/collections", { name: "orders" });
    await server.request("PUT", collection + "/schema", {
      expected_version: "0", mode: "strict",
      schema: { type: "object", required: ["n"], properties: { n: { type: "integer" } } },
    });
    const explorer = await browse(page, server, server.admin);
    await explorer.getByRole("button", { name: "New document" }).click();
    const create = page.getByRole("dialog", { name: "New document" });
    await create.getByLabel("Edit JSON").fill('{"_id":"a","n":"wrong"}');
    await create.getByRole("button", { name: "Create document" }).click();
    await expect(create.getByRole("alert")).toContainText("/n");
    await create.getByLabel("Edit JSON").fill('{"_id":"a","n":1}');
    await create.getByRole("button", { name: "Create document" }).click();
    await expect(create).toHaveCount(0);
    await explorer.getByRole("button", { name: "Inspect document" }).click();
    const editor = page.getByRole("dialog", { name: "Document a" });
    const json = editor.getByLabel("Edit JSON");
    await expect(json).toHaveValue(/"n"\s*:\s*1/);
    const before = await send(server, "GET", path);
    await send(server, "PUT", path, '{"_id":"a","n":2}', before.headers.get("etag"));
    await json.fill('{"_id":"a","n":3}');
    await editor.getByRole("button", { name: "Apply edit" }).click();
    await expect(editor.getByRole("alert")).toContainText("changed since you opened it");
    await expect(json).toHaveValue('{"_id":"a","n":3}');
    await expect(editor.getByRole("button", { name: "Apply edit" })).toBeDisabled();
    await editor.getByRole("button", { name: "Reload document" }).click();
    await expect(json).toHaveValue(/"n"\s*:\s*2/);
    await json.fill('{"_id":"a","n":4}');
    await editor.getByRole("button", { name: "Apply edit" }).click();
    await expect(editor.getByText("Document saved.")).toBeVisible();
    const current = await send(server, "GET", path);
    expect((await current.json()).document.n).toBe(4);
    await editor.getByRole("button", { name: "Delete document" }).click();
    await send(server, "PUT", path, '{"_id":"a","n":5}', current.headers.get("etag"));
    await editor.getByRole("button", { name: "Confirm delete" }).click();
    await expect(editor.getByRole("alert")).toContainText("changed since you opened it");
    await editor.getByRole("button", { name: "Reload document" }).click();
    await expect(json).toHaveValue(/"n"\s*:\s*5/);
    await editor.getByRole("button", { name: "Delete document" }).click();
    await editor.getByRole("button", { name: "Confirm delete" }).click();
    await expect(explorer.getByText("No documents in this collection.")).toBeVisible();

    await server.request("PUT", collection + "/schema", {
      expected_version: "1", mode: "warn",
      schema: { type: "object", required: ["n"], properties: { n: { type: "integer" } } },
    });
    await explorer.getByRole("button", { name: "New document" }).click();
    await create.getByLabel("Edit JSON").fill('{"_id":"warned","n":"wrong"}');
    await create.getByRole("button", { name: "Create document" }).click();
    const accepted = page.getByRole("dialog", { name: "Document warned" });
    await expect(accepted.getByText("Schema warnings")).toBeVisible();
    await expect(accepted.getByText("/n", { exact: true })).toBeVisible();
    await expect(accepted.getByRole("button", { name: "Create document" })).toHaveCount(0);
    await accepted.getByRole("button", { name: "Close", exact: true }).click();
    await expect(explorer.getByRole("rowheader", { name: "warned" })).toBeVisible();
  } finally {
    await server.stop();
  }
});
