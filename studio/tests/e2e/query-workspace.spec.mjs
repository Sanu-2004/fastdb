import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("explains and runs a scoped query with projected values and live statistics", async ({ page }) => {
  const server = await launchStudio();
  try {
    const catalog = "/api/v1/databases/showcase/collections";
    const path = catalog + "/orders";
    await server.request("POST", catalog, { name: "orders" });
    await server.request("POST", path + "/documents", { _id: "small", n: 2, hidden: "exclude this" });
    const inserted = await fetch(server.origin + path + "/documents", {
      method: "POST", headers: { Authorization: "Bearer " + server.admin, "Content-Type": "application/json" },
      body: '{"_id":"large","n":9007199254740993001,"hidden":"exclude this"}',
    });
    expect(inserted.status).toBe(201);
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.reader);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    const explorer = page.getByRole("region", { name: "Collection explorer" });
    await explorer.getByRole("button", { name: "Browse collections" }).click();
    await explorer.getByRole("button", { name: "orders", exact: true }).click();
    await explorer.getByRole("button", { name: "Query workspace" }).click();
    const workspace = page.getByRole("dialog", { name: "Query orders" });
    const query = workspace.getByLabel("Query JSON");
    await query.fill("{");
    await workspace.getByRole("button", { name: "Run query" }).click();
    await expect(workspace.getByRole("alert")).toContainText("valid JSON");
    await query.fill('{"filter":{"/n":{"$gte":2}},"projection":["/n"],"sort":[{"field":"/n","direction":"desc"}],"limit":1}');
    await workspace.getByRole("button", { name: "Explain query" }).click();
    const plan = workspace.getByRole("region", { name: "Query plan" });
    await expect(plan.getByText("collection_scan_sort", { exact: true })).toBeVisible();
    await expect(plan.getByText("/n", { exact: true })).toBeVisible();
    await workspace.getByRole("button", { name: "Run query" }).click();
    const results = workspace.getByRole("region", { name: "Query results" });
    await expect(results.getByText("collection_scan_sort", { exact: true })).toBeVisible();
    await expect(results.getByText("Documents examined", { exact: true })).toBeVisible();
    await expect(results.getByText("More matches available.")).toBeVisible();
    await expect(results.locator("pre")).toContainText("9007199254740993001");
    await expect(results.locator("pre")).toContainText('"large"');
    await expect(results.locator("pre")).not.toContainText("hidden");
    await workspace.getByRole("button", { name: "Next page" }).click();
    await expect(results.locator("pre")).toContainText('"small"');
    await expect(workspace.getByRole("button", { name: "Next page" })).toBeDisabled();
    await workspace.getByRole("button", { name: "First page" }).click();
    await expect(results.locator("pre")).toContainText('"large"');
    await server.request("POST", path + "/documents", { _id: "middle", n: 5 });
    await workspace.getByRole("button", { name: "Next page" }).click();
    await expect(workspace.getByRole("alert")).toContainText("continuation is stale");
    await workspace.getByRole("button", { name: "Restart query" }).click();
    await expect(results.locator("pre")).toContainText('"large"');
    await workspace.getByRole("button", { name: "Next page" }).click();
    await expect(results.locator("pre")).toContainText('"middle"');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  } finally {
    await server.stop();
  }
});
