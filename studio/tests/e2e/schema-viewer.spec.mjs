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
