import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("shows the active schema and dry-runs samples without writing documents", async ({ page }) => {
  const server = await launchStudio();
  try {
    const collections = "/api/v1/databases/showcase/collections";
    const endpoint = collections + "/orders/schema";
    await server.request("POST", collections, { name: "orders" });
    await server.request("PUT", endpoint, {
      mode: "strict", expected_version: "0",
      schema: { type: "object", required: ["n"], properties: { n: { type: "integer", minimum: 1 } } },
    });
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.reader);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    const explorer = page.getByRole("region", { name: "Collection explorer" });
    await explorer.getByRole("button", { name: "Browse collections" }).click();
    await explorer.getByRole("button", { name: "orders", exact: true }).click();
    await explorer.getByRole("button", { name: "View schema" }).click();
    const viewer = page.getByRole("dialog", { name: "Schema for orders" });
    await expect(viewer.getByRole("button", { name: "Edit schema" })).toHaveCount(0);
    await expect(viewer.getByText("Strict", { exact: true })).toBeVisible();
    await expect(viewer.getByText("1", { exact: true })).toBeVisible();
    await expect(viewer.locator("pre")).toContainText('"minimum":1');
    const sample = viewer.getByLabel("Sample JSON");
    const validate = viewer.getByRole("button", { name: "Validate sample" });
    await sample.fill('{"n":0}');
    await validate.click();
    await expect(viewer.getByText("Sample violates the active schema.")).toBeVisible();
    await expect(viewer.getByText("/n", { exact: true })).toBeVisible();
    await sample.fill('{"n":1}');
    await validate.click();
    await expect(viewer.getByText("Sample matches the active schema.")).toBeVisible();
    await expect(viewer.getByText("/n", { exact: true })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
    await viewer.getByRole("button", { name: "Close", exact: true }).click();
    await expect(explorer.getByText("No documents in this collection.")).toBeVisible();
    expect((await server.request("GET", endpoint)).version).toBe("1");
    expect((await server.request("POST", collections + "/orders/query", { limit: 25 })).documents).toEqual([]);
  } finally {
    await server.stop();
  }
});

test("reviews and confirms schema migration, rejects stale editors, and opens version history", async ({ page }) => {
  const server = await launchStudio();
  try {
    const collections = "/api/v1/databases/showcase/collections";
    const endpoint = collections + "/orders/schema";
    await server.request("POST", collections, { name: "orders" });
    await server.request("POST", collections + "/orders/documents", { _id: "legacy", n: 0 });
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.admin);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    const explorer = page.getByRole("region", { name: "Collection explorer" });
    await explorer.getByRole("button", { name: "Browse collections" }).click();
    await explorer.getByRole("button", { name: "orders", exact: true }).click();
    await explorer.getByRole("button", { name: "View schema" }).click();
    const viewer = page.getByRole("dialog", { name: "Schema for orders" });
    await expect(viewer.getByText("No schema is configured.")).toBeVisible();
    const review = viewer.getByRole("button", { name: "Check compatibility" });
    const publish = viewer.getByRole("button", { name: "Publish schema" });
    await viewer.getByRole("button", { name: "Edit schema" }).click();
    await viewer.getByLabel("Proposed mode").selectOption("warn");
    await viewer.getByLabel("Proposed schema JSON").fill("true");
    await review.click();
    await expect(viewer.getByText("Compatibility check passed.")).toBeVisible();
    await publish.click();
    await expect(viewer.getByText("Schema version 1 published.")).toBeVisible();
    expect(await server.request("GET", endpoint)).toMatchObject({ version: "1", mode: "warn", schema: true });

    await viewer.getByRole("button", { name: "Edit schema" }).click();
    await viewer.getByLabel("Proposed mode").selectOption("strict");
    const source = viewer.getByLabel("Proposed schema JSON");
    await source.fill("{");
    await review.click();
    await expect(viewer.getByRole("alert")).toContainText("valid JSON");
    const candidate = '{"required":["n"],"properties":{"n":{"minimum":1}}}';
    await source.fill(candidate);
    await review.click();
    await expect(viewer.getByText("1 of 1 documents are incompatible.")).toBeVisible();
    await expect(viewer.getByText("legacy", { exact: true })).toBeVisible();
    await expect(viewer.getByText("/n", { exact: true })).toBeVisible();
    await expect(publish).toBeDisabled();
    await viewer.getByLabel("Confirm incompatible change").check();
    await server.request("POST", collections + "/orders/documents", { _id: "newer", n: 0 });
    await publish.click();
    await expect(viewer.getByRole("alert")).toContainText("schema or reviewed data changed");
    await expect(source).toHaveValue(candidate);
    expect((await server.request("GET", endpoint)).version).toBe("1");
    await viewer.getByRole("button", { name: "Reload active schema" }).click();
    await review.click();
    await expect(viewer.getByText("2 of 2 documents are incompatible.")).toBeVisible();
    await expect(viewer.getByLabel("Confirm incompatible change")).not.toBeChecked();
    await viewer.getByLabel("Confirm incompatible change").check();
    await publish.click();
    await expect(viewer.getByText("Schema version 2 published.")).toBeVisible();
    const stored = await server.request("POST", collections + "/orders/query", {});
    expect(stored.documents.map((row) => row.document.n)).toEqual([0, 0]);

    await viewer.getByLabel("Schema version").fill("1");
    await viewer.getByRole("button", { name: "Load version" }).click();
    await expect(viewer.getByText("Historical version 1")).toBeVisible();
    await expect(viewer.getByText("Warn", { exact: true })).toBeVisible();
    await expect(viewer.locator("pre")).toHaveText("true");
    await viewer.getByRole("button", { name: "Back to active schema" }).click();
    await viewer.getByRole("button", { name: "Edit schema" }).click();
    await viewer.getByLabel("Proposed mode").selectOption("schemaless");
    await review.click();
    await expect(viewer.getByText("Compatibility check passed.")).toBeVisible();
    await server.request("PUT", endpoint, { mode: "schemaless", expected_version: "2" });
    await publish.click();
    await expect(viewer.getByRole("alert")).toContainText("schema or reviewed data changed");
    expect((await server.request("GET", endpoint)).version).toBe("3");
  } finally {
    await server.stop();
  }
});
