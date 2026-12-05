import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

async function openIndexes(page, server, bearer) {
  await page.goto(server.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(bearer);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByRole("button", { name: "showcase", exact: true }).click();
  const explorer = page.getByRole("region", { name: "Collection explorer" });
  await explorer.getByRole("button", { name: "Browse collections" }).click();
  await explorer.getByRole("button", { name: "items", exact: true }).click();
  await explorer.getByRole("button", { name: "Manage indexes" }).click();
  return page.getByRole("dialog", { name: "Indexes for items" });
}

test("inspects scoped indexes and tracks real failed, created and rebuilt jobs", async ({ page }) => {
  const server = await launchStudio();
  try {
    const collections = "/api/v1/databases/showcase/collections";
    const path = collections + "/items";
    await server.request("POST", collections, { name: "items" });
    for (const id of ["a", "b"]) await server.request("POST", path + "/documents", { _id: id, n: 1 });
    await server.request("POST", path + "/indexes", {
      name: "existing", fields: [{ field: "/_id", direction: "asc" }],
    });
    await page.setViewportSize({ width: 360, height: 800 });
    let indexes = await openIndexes(page, server, server.reader);
    await expect(indexes.getByRole("rowheader", { name: "existing" })).toBeVisible();
    await expect(indexes.getByRole("button", { name: "New index" })).toHaveCount(0);

    indexes = await openIndexes(page, server, server.admin);
    await indexes.getByRole("button", { name: "New index" }).click();
    await indexes.getByLabel("Index name").fill("n_up");
    await indexes.getByLabel("Field 1 pointer").fill("/n");
    await indexes.getByLabel("Unique values").check();
    await indexes.getByRole("button", { name: "Create index" }).click();
    const job = indexes.getByRole("region", { name: "Index job" });
    await expect(job.getByText("Failed", { exact: true })).toBeVisible();
    await expect(job.getByText("conflict", { exact: true })).toBeVisible();
    await expect(indexes.getByRole("rowheader", { name: "n_up" })).toHaveCount(0);
    await indexes.getByLabel("Unique values").uncheck();
    await indexes.getByRole("button", { name: "Create index" }).click();
    await expect(job.getByText("Succeeded", { exact: true })).toBeVisible();
    const row = indexes.getByRole("row").filter({ has: page.getByRole("rowheader", { name: "n_up", exact: true }) });
    await expect(row).toBeVisible();
    const initial = (await server.request("GET", path + "/indexes")).indexes.find((entry) => entry.name === "n_up");
    await row.getByRole("button", { name: "Rebuild" }).click();
    await expect(job.getByText("Rebuild index", { exact: true })).toBeVisible();
    await expect(job.getByText("Succeeded", { exact: true })).toBeVisible();
    const rebuilt = (await server.request("GET", path + "/indexes")).indexes.find((entry) => entry.name === "n_up");
    expect(rebuilt.id).not.toBe(initial.id);
    expect((await server.request("POST", path + "/query/explain", {
      index: "n_up", sort: [{ field: "/n", direction: "asc" }],
    })).strategy).toBe("index_scan");
    await row.getByRole("button", { name: "Drop" }).click();
    await indexes.getByRole("button", { name: "Confirm drop" }).click();
    await expect(row).toHaveCount(0);
    expect((await server.request("GET", path + "/indexes")).indexes.map((entry) => entry.name)).toEqual(["existing"]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  } finally {
    await server.stop();
  }
});
